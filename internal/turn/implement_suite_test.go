package turn

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cloudvane/litefactory/internal/bugchecks"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
)

const implementSuiteRecipe = `version: 1
phases:
  regression:
    commands:
      - argv: ["run-tests"]
        cwd: "."
        timeout_seconds: 5
  focused:
    commands:
      - argv: ["run-tests"]
        cwd: "."
        timeout_seconds: 5
  full:
    commands:
      - argv: ["run-tests"]
        cwd: "."
        timeout_seconds: 5
`

// suiteRunnerFake stands in for the check sandbox. It reads the test states the
// checked-out commit declares in results/*.txt, one "name state" per line,
// later files overriding earlier ones, and writes them as a JUnit report where
// LF_JUNIT_XML points. A "deleted" test is left out, a "flaky" test fails on
// its first run and passes on the next, and a "cannot" line makes the command
// end without a confirmed exit.
type suiteRunnerFake struct {
	mu     sync.Mutex
	flaky  map[string]int
	calls  []suiteRunnerCall
	noXML  bool
	broken bool
}

type suiteRunnerCall struct {
	worktree string
	argv     []string
	env      map[string]string
	writable []string
}

func (f *suiteRunnerFake) run(_ context.Context, worktree string, command config.BugCheckCommand, env, writable []string) bugchecks.CommandResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := suiteRunnerCall{worktree: worktree, argv: command.Argv, env: map[string]string{}, writable: writable}
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		call.env[name] = value
	}
	f.calls = append(f.calls, call)
	states := map[string]string{}
	files, _ := filepath.Glob(filepath.Join(worktree, "results", "*.txt"))
	slices.Sort(files)
	for _, file := range files {
		data, _ := os.ReadFile(file)
		for line := range strings.SplitSeq(string(data), "\n") {
			if name, state, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				states[name] = state
			}
		}
	}
	zero, one := 0, 1
	if slices.Contains(mapsValues(states), "cannot") {
		return bugchecks.CommandResult{Outcome: "blocked", Reason: "the test runner crashed", CleanupConfirmed: true}
	}
	var xml strings.Builder
	xml.WriteString(`<?xml version="1.0"?><testsuites><testsuite name="all">`)
	failed := false
	names := make([]string, 0, len(states))
	for name := range states {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		state := states[name]
		if state == "flaky" {
			if f.flaky == nil {
				f.flaky = map[string]int{}
			}
			f.flaky[name]++
			state = "failed"
			if f.flaky[name]%2 == 0 {
				state = "passed"
			}
		}
		switch state {
		case "deleted":
		case "passed":
			fmt.Fprintf(&xml, `<testcase classname="tests" name=%q/>`, name)
		case "skipped":
			fmt.Fprintf(&xml, `<testcase classname="tests" name=%q><skipped/></testcase>`, name)
		case "error":
			failed = true
			fmt.Fprintf(&xml, `<testcase classname="tests" name=%q><error message="setup broke"/></testcase>`, name)
		default:
			failed = true
			fmt.Fprintf(&xml, `<testcase classname="tests" name=%q><failure message="assert False"/></testcase>`, name)
		}
	}
	xml.WriteString(`</testsuite></testsuites>`)
	report := xml.String()
	if f.broken {
		report = "<testsuites><testsuite>"
	}
	if !f.noXML {
		if err := os.WriteFile(call.env[suiteEnvJUnit], []byte(report), 0o600); err != nil {
			return bugchecks.CommandResult{Outcome: "blocked", Reason: err.Error()}
		}
	}
	if failed {
		return bugchecks.CommandResult{Outcome: "failed", Exit: &one, CleanupConfirmed: true, CaptureComplete: true}
	}
	return bugchecks.CommandResult{Outcome: "passed", Exit: &zero, CleanupConfirmed: true, CaptureComplete: true}
}

func mapsValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// suiteGit is a real feature branch with the merge activity, the suite steps
// and the fake runner wired to it.
type suiteGit struct {
	*implementGit
	runner *suiteRunnerFake
	suite  *implementSuite
	seed   int64
}

func newSuiteGit(t *testing.T) *suiteGit {
	t.Helper()
	g := newImplementGit(t, implementStories(4, nil)...)
	g.repo.WriteFile(".litefactory/bug-checks.yaml", implementSuiteRecipe)
	g.repo.Commit("add the check recipe")
	g.repo.Git("push", "--quiet", "origin", gittest.DefaultBranch)
	g.ready()
	s := &suiteGit{implementGit: g, runner: &suiteRunnerFake{}, seed: 4242}
	b := g.bindings
	s.suite = &implementSuite{rt: &implementRuntime{}, bindings: &b, run: s.runner.run, seed: func() int64 { return s.seed }}
	return s
}

// mergeStory publishes a story that sets test states and merges it.
func (s *suiteGit) mergeStory(key string, states ...string) string {
	s.t.Helper()
	s.pushStory(key, "results/"+key+".txt", strings.Join(states, "\n")+"\n")
	s.drive(key, store.ImplementDone, implementClock)
	res, out, err := s.merge()
	if err != nil || res.Outcome != "merged" {
		s.t.Fatalf("merge %s: %s %+v %v", key, res.Outcome, out, err)
	}
	return out.Commit
}

// pushFeature commits test states straight onto the feature branch.
func (s *suiteGit) pushFeature(file string, states ...string) string {
	s.t.Helper()
	s.repo.Git("fetch", "--quiet", "origin")
	s.repo.Git("checkout", "--quiet", "-B", "feature-fix", "origin/"+implementFeature)
	s.repo.WriteFile(file, strings.Join(states, "\n")+"\n")
	head := s.repo.Commit("fix on the feature branch")
	s.repo.Git("push", "--quiet", "origin", "HEAD:refs/heads/"+implementFeature)
	s.repo.Git("checkout", "--quiet", gittest.DefaultBranch)
	return head
}

func (s *suiteGit) step(name string, fn implementStepFunc, into any) string {
	s.t.Helper()
	res, err := fn(s.t.Context(), Options{}, s.req())
	if err != nil {
		s.t.Fatalf("%s: %v", name, err)
	}
	if into != nil {
		if err := json.Unmarshal(res.Output, into); err != nil {
			s.t.Fatalf("%s output: %v", name, err)
		}
	}
	return res.Outcome
}

func (s *suiteGit) runSuite() (string, implementSuiteOutput) {
	s.t.Helper()
	var out implementSuiteOutput
	return s.step("suite", s.suite.suite, &out), out
}

func (s *suiteGit) gate() string {
	s.t.Helper()
	return s.step("gate", s.suite.mergeGate, nil)
}

func (s *suiteGit) tests(runID int64) map[string]store.ImplementSuiteTest {
	s.t.Helper()
	tests, err := s.db.ImplementSuiteTests(s.t.Context(), runID)
	if err != nil {
		s.t.Fatal(err)
	}
	out := map[string]store.ImplementSuiteTest{}
	for _, t := range tests {
		out[t.TestID] = t
	}
	return out
}

func TestTP014AfterEveryMergeTheSuiteGuardsGreenTests(t *testing.T) {
	t.Run("a green test turning red stops merges and is reported", func(t *testing.T) {
		s := newSuiteGit(t)
		first := s.mergeStory("story-001", "t1 passed", "t2 passed")
		if outcome, out := s.runSuite(); outcome != "clean" || out.Commit != first || out.Story != "story-001" {
			t.Fatalf("first suite = %s %+v", outcome, out)
		}
		if got := s.gate(); got != "open" {
			t.Fatalf("gate after a clean suite = %s", got)
		}
		broke := s.mergeStory("story-002", "t1 failed")
		outcome, out := s.runSuite()
		if outcome != "regression" || out.Story != "story-002" || out.Commit != broke || out.LastGreen != first || !slices.Equal(out.Regressions, []string{"tests::t1"}) {
			t.Fatalf("suite after the breaking merge = %s %+v", outcome, out)
		}
		if got := s.tests(out.RunID)["tests::t1"]; !got.Regression || got.Status != store.ImplementTestFailed || got.RerunStatus != store.ImplementTestFailed {
			t.Fatalf("stored t1 = %+v, want a regression confirmed by the rerun", got)
		}
		if outcome := s.step("regression", s.suite.regression, nil); outcome != "published" {
			t.Fatalf("regression report = %s", outcome)
		}
		reports := s.forge.bodies(implementParent.Issue)
		if len(reports) != 1 {
			t.Fatalf("parent comments = %q", reports)
		}
		for _, want := range []string{implementRegressionMarker(implementParent.String(), out.RunID), "tests::t1", first, broke, "story-002", "4242"} {
			if !strings.Contains(reports[0], want) {
				t.Errorf("the report does not name %q:\n%s", want, reports[0])
			}
		}
		s.step("regression", s.suite.regression, nil)
		if got := len(s.forge.bodies(implementParent.Issue)); got != 1 {
			t.Fatalf("the report was posted %d times", got)
		}
		if got := s.gate(); got != "stopped" {
			t.Fatalf("gate on the broken head = %s, want stopped", got)
		}

		// A fix on the feature branch moves the head: the gate rechecks, the
		// suite on the new head is clean and merges restart.
		fixed := s.pushFeature("results/story-002.txt", "t1 passed")
		if got := s.gate(); got != "recheck" {
			t.Fatalf("gate after the head moved = %s, want recheck", got)
		}
		if outcome, out := s.runSuite(); outcome != "clean" || out.Commit != fixed || out.Story != "" {
			t.Fatalf("suite on the fixed head = %s %+v", outcome, out)
		}
		if got := s.gate(); got != "open" {
			t.Fatalf("gate after a clean suite on the new head = %s, want open", got)
		}
	})

	t.Run("a red test that was never green blocks nothing", func(t *testing.T) {
		s := newSuiteGit(t)
		s.mergeStory("story-001", "t1 passed", "test_tp_020_planned failed")
		if outcome, out := s.runSuite(); outcome != "clean" || len(out.Regressions) != 0 {
			t.Fatalf("suite with a not-yet-built test = %s %+v", outcome, out)
		}
		s.mergeStory("story-002", "test_tp_021_planned error")
		outcome, out := s.runSuite()
		if outcome != "clean" || len(out.Regressions) != 0 {
			t.Fatalf("second suite = %s %+v", outcome, out)
		}
		if got := s.tests(out.RunID)["tests::test_tp_020_planned"]; got.Status != store.ImplementTestFailed || got.Regression {
			t.Fatalf("stored red test = %+v", got)
		}
		if len(s.runner.calls) != 2 {
			t.Fatalf("runs = %d, want no rerun for tests that were never green", len(s.runner.calls))
		}
		if got := s.gate(); got != "open" {
			t.Fatalf("gate = %s", got)
		}
	})

	t.Run("a deleted green test is a regression", func(t *testing.T) {
		s := newSuiteGit(t)
		s.mergeStory("story-001", "t1 passed", "t2 passed")
		s.runSuite()
		s.mergeStory("story-002", "t2 deleted")
		outcome, out := s.runSuite()
		if outcome != "regression" || !slices.Equal(out.Regressions, []string{"tests::t2"}) {
			t.Fatalf("suite after the deletion = %s %+v", outcome, out)
		}
		if got := s.tests(out.RunID)["tests::t2"]; got.Status != store.ImplementTestMissing || got.RerunStatus != store.ImplementTestMissing {
			t.Fatalf("stored t2 = %+v", got)
		}
		if got := s.gate(); got != "stopped" {
			t.Fatalf("gate = %s", got)
		}
	})

	t.Run("a suite that cannot run stops merges and is not a pass", func(t *testing.T) {
		s := newSuiteGit(t)
		s.mergeStory("story-001", "t1 passed")
		s.runSuite()
		s.mergeStory("story-002", "runner cannot")
		outcome, out := s.runSuite()
		if outcome != "regression" || !strings.Contains(out.Reason, "could not run") || !strings.Contains(out.Reason, "the test runner crashed") {
			t.Fatalf("suite that cannot run = %s %+v", outcome, out)
		}
		if got := s.gate(); got != "stopped" {
			t.Fatalf("gate = %s", got)
		}
		s.step("regression", s.suite.regression, nil)
		if reports := s.forge.bodies(implementParent.Issue); len(reports) != 1 || !strings.Contains(reports[0], "could not run") {
			t.Fatalf("report = %q", reports)
		}
		for name, setup := range map[string]func(*suiteRunnerFake){
			"no report":         func(f *suiteRunnerFake) { f.noXML = true },
			"unreadable report": func(f *suiteRunnerFake) { f.broken = true },
		} {
			s := newSuiteGit(t)
			setup(s.runner)
			s.mergeStory("story-001", "t1 failed")
			if outcome, out := s.runSuite(); outcome != "regression" || !strings.Contains(out.Reason, "could not run") {
				t.Fatalf("%s: first suite = %s %+v, want a regression even without a baseline", name, outcome, out)
			}
		}
	})

	t.Run("a passing stack that writes no report is clean until it hides a green test", func(t *testing.T) {
		s := newSuiteGit(t)
		s.runner.noXML = true
		s.mergeStory("story-001", "t1 passed")
		if outcome, out := s.runSuite(); outcome != "clean" {
			t.Fatalf("a passing suite without per-test results = %s %+v", outcome, out)
		}
		s.runner.noXML = false
		s.mergeStory("story-002", "t2 passed")
		if outcome, out := s.runSuite(); outcome != "clean" {
			t.Fatalf("first suite with a report = %s %+v", outcome, out)
		}
		s.runner.noXML = true
		s.mergeStory("story-003", "t3 passed")
		if outcome, out := s.runSuite(); outcome != "regression" || len(out.Regressions) == 0 {
			t.Fatalf("a suite that stops reporting green tests = %s %+v", outcome, out)
		}
	})

	t.Run("a failure that passes on the one rerun is possibly flaky, not a regression", func(t *testing.T) {
		s := newSuiteGit(t)
		s.mergeStory("story-001", "t1 passed", "t2 passed")
		s.runSuite()
		s.mergeStory("story-002", "t1 flaky")
		outcome, out := s.runSuite()
		if outcome != "clean" || len(out.Regressions) != 0 || !slices.Equal(out.Flaky, []string{"tests::t1"}) {
			t.Fatalf("suite with a flaky test = %s %+v", outcome, out)
		}
		got := s.tests(out.RunID)["tests::t1"]
		if got.Status != store.ImplementTestFailed || got.RerunStatus != store.ImplementTestPassed || got.Regression || !strings.Contains(got.Note, "possibly flaky") {
			t.Fatalf("stored t1 = %+v", got)
		}
		if run, err := s.db.GetImplementSuiteRun(t.Context(), out.RunID); err != nil || !run.Reran {
			t.Fatalf("run = %+v, %v", run, err)
		}
		if got := s.gate(); got != "open" {
			t.Fatalf("gate = %s", got)
		}
	})

	t.Run("a merge whose suite did not run is rechecked before the next merge", func(t *testing.T) {
		s := newSuiteGit(t)
		s.mergeStory("story-001", "t1 passed")
		if got := s.gate(); got != "recheck" {
			t.Fatalf("gate with an untested merge on the head = %s, want recheck", got)
		}
		s.runSuite()
		if got := s.gate(); got != "open" {
			t.Fatalf("gate = %s", got)
		}
	})
}

func TestTP015SuitePassesSeedAndParallelAndRecordsTheSeed(t *testing.T) {
	s := newSuiteGit(t)
	s.suite.seed = nil
	s.mergeStory("story-001", "t1 passed", "t2 passed")
	outcome, out := s.runSuite()
	if outcome != "clean" || len(s.runner.calls) != 1 {
		t.Fatalf("suite = %s %+v, calls %d", outcome, out, len(s.runner.calls))
	}
	call := s.runner.calls[0]
	seed, err := strconv.ParseInt(call.env[suiteEnvSeed], 10, 64)
	if err != nil || seed < 1 || seed != out.Seed {
		t.Fatalf("LF_TEST_SEED = %q, output seed %d", call.env[suiteEnvSeed], out.Seed)
	}
	if call.env[suiteEnvParallel] != "auto" {
		t.Fatalf("LF_TEST_PARALLEL = %q", call.env[suiteEnvParallel])
	}
	junit := call.env[suiteEnvJUnit]
	if !filepath.IsAbs(junit) || strings.HasPrefix(junit, call.worktree) || len(call.writable) != 1 || filepath.Dir(junit) != call.writable[0] {
		t.Fatalf("LF_JUNIT_XML = %q, worktree %q, writable %v", junit, call.worktree, call.writable)
	}
	if _, err := os.Stat(junit); !os.IsNotExist(err) {
		t.Fatalf("the report directory was not removed: %v", err)
	}
	run, err := s.db.GetImplementSuiteRun(t.Context(), out.RunID)
	if err != nil || run.Seed != seed {
		t.Fatalf("stored run = %+v, %v", run, err)
	}

	// The confirming rerun uses the same seed, and both runs see it.
	s.mergeStory("story-002", "t1 failed")
	s.runner.calls = nil
	_, out = s.runSuite()
	if len(s.runner.calls) != 2 || s.runner.calls[0].env[suiteEnvSeed] != s.runner.calls[1].env[suiteEnvSeed] || s.runner.calls[0].env[suiteEnvSeed] != strconv.FormatInt(out.Seed, 10) {
		t.Fatalf("rerun calls = %+v, seed %d", s.runner.calls, out.Seed)
	}

	// A suite already recorded on the feature head is replayed, not run again.
	s.runner.calls = nil
	if outcome, out := s.runSuite(); outcome != "regression" || !out.Replayed || len(s.runner.calls) != 0 {
		t.Fatalf("replay = %s %+v, calls %d", outcome, out, len(s.runner.calls))
	}
}

func TestImplementSuiteRetriesWhileAnotherSuiteHoldsTheLock(t *testing.T) {
	s := newSuiteGit(t)
	unlock, err := s.db.LockSuite(t.Context(), s.bindings.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()
	if outcome, _ := s.runSuite(); outcome != "retry" || len(s.runner.calls) != 0 {
		t.Fatalf("suite under a held lock = %s, calls %d", outcome, len(s.runner.calls))
	}
}

func TestImplementStoryTestsSelectTheStoryPlannedTests(t *testing.T) {
	g := newImplementGit(t, implementStories(1, nil)...)
	g.repo.WriteFile(".litefactory/bug-checks.yaml", implementSuiteRecipe)
	g.repo.WriteFile("results/a.txt", "test_tp_010_create passed\ntest_tp_0100_other failed\nunrelated failed\n")
	g.repo.WriteFile("seeds/fresh.sql", "select 1;\n")
	g.repo.WriteFile(".litefactory/test-states.yaml", "version: 1\nadopted: true\nstates:\n  fresh:\n    seed: \"true\"\n    inputs: [seeds/fresh.sql]\n")
	g.repo.Commit("story work")
	g.ready()
	g.drive("story-001", store.ImplementRunning, implementClock)
	worktree, err := g.clone.WorktreeAdd(t.Context(), filepath.Join(t.TempDir(), "story"), git.WorktreeAddOptions{Branch: "story-checkout", CreateFrom: gittest.DefaultBranch})
	if err != nil {
		t.Fatal(err)
	}
	runner := &suiteRunnerFake{}
	s := &implementSuite{rt: &implementRuntime{}, run: runner.run, worktree: func() (*git.Worktree, error) { return worktree, nil }}
	opts := Options{DB: g.db}
	row := g.row("story-001")
	body := "## Tests\n- TP-010 (e2e): creates the widget\n- TP-011 (unit): deletes it\n"
	decode := func(res ActivityResult) implementStoryTestsOutput {
		var out implementStoryTestsOutput
		if err := json.Unmarshal(res.Output, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	res, err := s.runStoryTests(t.Context(), opts, row, body)
	if out := decode(res); err != nil || res.Outcome != "green" || out.Selected != 1 || out.Selector != "tp_010 or tp_011" {
		t.Fatalf("green = %s %+v %v", res.Outcome, out, err)
	}
	if got := runner.calls[0].env[suiteEnvSelect]; got != "tp_010 or tp_011" {
		t.Fatalf("LF_TEST_SELECT = %q", got)
	}

	res, err = s.runStoryTests(t.Context(), opts, row, "- TP-012: not written yet\n")
	if err != nil || res.Outcome != "none" {
		t.Fatalf("no carried id = %s %v", res.Outcome, err)
	}
	res, err = s.runStoryTests(t.Context(), opts, row, "no planned tests\n")
	if err != nil || res.Outcome != "none" {
		t.Fatalf("no plan = %s %v", res.Outcome, err)
	}

	if err := os.WriteFile(filepath.Join(worktree.Path(), "results", "a.txt"), []byte("test_tp_010_create failed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err = s.runStoryTests(t.Context(), opts, row, body)
	if out := decode(res); err != nil || res.Outcome != "red" || len(out.Failing) != 1 || !strings.Contains(out.Failing[0], "test_tp_010_create") {
		t.Fatalf("red = %s %+v %v", res.Outcome, out, err)
	}
	if got := g.row("story-001"); got.Attempts != 1 || !strings.Contains(got.LastFailure, "test_tp_010_create") {
		t.Fatalf("the red run is not the attempt's failure: %+v", got)
	}
}

func TestCarriesTokenMatchesWholeTestPlanNumbers(t *testing.T) {
	for id, want := range map[string]bool{
		"tests::test_tp_010_create": true,
		"TestTP_010":                true,
		"tests::test_tp_0100":       false,
		"tests::test_tp_01":         false,
		"tests::other_tp_010":       true,
	} {
		if got := carriesToken(id, []string{"tp_010"}); got != want {
			t.Errorf("carriesToken(%q) = %v, want %v", id, got, want)
		}
	}
}
