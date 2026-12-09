package turn

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/bugchecks"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/testenv"
	"github.com/cloudvane/litefactory/internal/testscope"
)

// testFirstFixtureDir holds the story-003 end-to-end fixtures: a sample
// python-fastapi repository without a state file, the files the fake test
// engineer writes during its one-time setup, and an approved two-story plan
// whose story bodies carry test-plan lines.
const testFirstFixtureDir = "testdata/testfirst"

// testFirstFiles reads every file under a fixture directory, by slash path.
func testFirstFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	root := filepath.Join(testFirstFixtureDir, dir)
	files := map[string]string{}
	mustProgress(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(raw)
		return nil
	}))
	if len(files) == 0 {
		t.Fatalf("fixture %s is empty", dir)
	}
	return files
}

func writeTestFirstFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		mustProgress(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustProgress(t, os.WriteFile(full, []byte(content), 0o600))
	}
}

// seedRepoStateless commits the repo-stateless fixture on main, so the feature
// branch Plan leaves starts from it.
func seedRepoStateless(t *testing.T, f *fixture) {
	t.Helper()
	for rel, content := range testFirstFiles(t, "repo-stateless") {
		f.repo.WriteFile(rel, content)
	}
	f.repo.Commit("sample python-fastapi service without a state file")
	f.repo.Git("push", "--quiet", "origin", "HEAD:refs/heads/main")
}

// collectTestsIn lists the test functions of the checkout's tests directory
// the way pytest collection names them, with no declared state.
func collectTestsIn(t *testing.T, dir string) []testenv.CollectedTest {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "tests", "test_*.py"))
	mustProgress(t, err)
	var tests []testenv.CollectedTest
	for _, m := range matches {
		raw, err := os.ReadFile(m)
		mustProgress(t, err)
		for line := range strings.SplitSeq(string(raw), "\n") {
			if name, ok := strings.CutPrefix(line, "def "); ok {
				name, _, _ = strings.Cut(name, "(")
				tests = append(tests, testenv.CollectedTest{ID: "tests/" + filepath.Base(m) + "::" + name})
			}
		}
	}
	return tests
}

// TestTP010RealGraphStartsTestPreparationBeforeAnyStory drives the real
// Implement graph through Execute: the first coordinator pass on the
// repo-stateless fixture reaches tests_due=due straight after the base sync,
// before env_prepare, merge or ready. The agent nodes after it need the
// per-attempt result socket, so the rest of the flow is driven step by step in
// TestTP010FirstRunAdoptsNamedStatesBeforeEnvironments.
func TestTP010RealGraphStartsTestPreparationBeforeAnyStory(t *testing.T) {
	f, _, req := assembledImplementFixture(t, lifecycleMCPHost(func(context.Context, agent.Request) (*agent.RunResult, error) {
		t.Error("no agent runs before the coordinator pass rests at test_prepare")
		return nil, nil
	}))
	enableWorkerSyncFixture(f)
	seedRepoStateless(t, f)
	parent := seedImplementParent(t, f, store.ManagedStory{Key: "story-001", IssueNumber: 201, IssueID: 7001})
	out, err := Execute(t.Context(), f.opts, req)
	if err != nil || !out.ResearchGraph {
		t.Fatalf("%+v %v", out, err)
	}
	trail := implementTrail(t, f)
	due := trailIndex(trail, "tests_due:due")
	if due < 0 || trailIndex(trail, "sync_start:current") > due {
		t.Fatalf("tests_due=due follows the base sync: %v", trail)
	}
	for _, step := range trail {
		for _, later := range []string{"env_prepare:", "merge:", "ready:", "engineer_due:"} {
			if strings.HasPrefix(step, later) {
				t.Fatalf("%s ran before test preparation: %v", step, trail)
			}
		}
	}
	instance, err := f.db.LatestWorkflowInstance(t.Context(), f.session.ID, "implement")
	mustProgress(t, err)
	if instance.CurrentNode != "test_prepare" {
		t.Fatalf("the coordinator is owed the test manager next: %+v", instance)
	}
	if rows := implementStatesOf(t, f, parent); rows["story-001"].State == store.ImplementRunning {
		t.Fatalf("no story starts before test preparation: %+v", rows)
	}
}

// pytestFake plays pytest for the python fixtures: it collects the
// `def test_` functions of tests/test_*.py in the checkout, honours
// LF_TEST_SELECT as pytest's -k "tp_010 or tp_011", and writes a JUnit report
// to LF_JUNIT_XML. A test passes unless its file carries a line
// "# requires: <path>: <text>" whose product file does not hold the text yet.
type pytestFake struct {
	mu    sync.Mutex
	calls []map[string]string
}

func (p *pytestFake) run(_ context.Context, worktree string, _ config.BugCheckCommand, env, _ []string) bugchecks.CommandResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	vars := map[string]string{}
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		vars[name] = value
	}
	p.calls = append(p.calls, vars)
	var selectors []string
	if sel := vars[suiteEnvSelect]; sel != "" {
		selectors = strings.Split(sel, " or ")
	}
	files, _ := filepath.Glob(filepath.Join(worktree, "tests", "test_*.py"))
	slices.Sort(files)
	var xml strings.Builder
	xml.WriteString(`<?xml version="1.0"?><testsuites><testsuite name="pytest">`)
	failed := false
	for _, file := range files {
		raw, _ := os.ReadFile(file)
		green := true
		var names []string
		for line := range strings.SplitSeq(string(raw), "\n") {
			if req, ok := strings.CutPrefix(line, "# requires: "); ok {
				path, text, _ := strings.Cut(req, ": ")
				product, err := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(path)))
				green = green && err == nil && strings.Contains(string(product), text)
			}
			if name, ok := strings.CutPrefix(line, "def "); ok {
				name, _, _ = strings.Cut(name, "(")
				names = append(names, name)
			}
		}
		for _, name := range names {
			if len(selectors) > 0 && !slices.ContainsFunc(selectors, func(s string) bool { return strings.Contains(name, s) }) {
				continue
			}
			class := "tests." + strings.TrimSuffix(filepath.Base(file), ".py")
			if green {
				fmt.Fprintf(&xml, `<testcase classname=%q name=%q/>`, class, name)
				continue
			}
			failed = true
			fmt.Fprintf(&xml, `<testcase classname=%q name=%q><failure message="AssertionError: not built yet"/></testcase>`, class, name)
		}
	}
	xml.WriteString(`</testsuite></testsuites>`)
	if err := os.WriteFile(vars[suiteEnvJUnit], []byte(xml.String()), 0o600); err != nil {
		return bugchecks.CommandResult{Outcome: "blocked", Reason: err.Error()}
	}
	zero, one := 0, 1
	if failed {
		return bugchecks.CommandResult{Outcome: "failed", Exit: &one, CleanupConfirmed: true, CaptureComplete: true}
	}
	return bugchecks.CommandResult{Outcome: "passed", Exit: &zero, CleanupConfirmed: true, CaptureComplete: true}
}

// fakeTestEnv stands in for the test-environment service: every request
// leases a copy of the state and every release gives it back.
type fakeTestEnv struct {
	mu       sync.Mutex
	requests []string
	released []string
	leased   map[string]bool
}

func (e *fakeTestEnv) Request(_ context.Context, state string, _ testenv.RequestOptions) (*testenv.Descriptor, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.requests = append(e.requests, state)
	id := fmt.Sprintf("%s-%d", state, len(e.requests))
	if e.leased == nil {
		e.leased = map[string]bool{}
	}
	e.leased[id] = true
	return &testenv.Descriptor{ID: id, State: state, Template: "tpl_" + state, DSN: "postgres://127.0.0.1:1/" + id}, nil
}

func (e *fakeTestEnv) Release(_ context.Context, id string, _ bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.released = append(e.released, id)
	delete(e.leased, id)
	return nil
}

func (e *fakeTestEnv) open(context.Context, string, string) (TestEnvService, func() error, error) {
	return e, nil, nil
}

// testFirstFlow is the Implement job of the fixtures on real git: the feature
// branch on a bare origin, the coordinator's checkout of it, the merge and
// suite steps, and the step handlers of the captured graph. The graph's own
// routing (graphexec.Decide on the captured implement.dot) picks every next
// step; agent nodes are played by the test.
type testFirstFlow struct {
	*implementGit
	t      *testing.T
	env    *fakeTestEnv
	py     *pytestFake
	suite  *implementSuite
	coord  *implementRuntime
	opts   Options
	trail  []string
	bodies map[string]string
}

func newTestFirstFlow(t *testing.T, adopted bool) *testFirstFlow {
	t.Helper()
	ctx := t.Context()
	g := newImplementGit(t, implementStories(2, nil)...)
	for rel, content := range testFirstFiles(t, "repo-stateless") {
		g.repo.WriteFile(rel, content)
	}
	if adopted {
		for rel, content := range testFirstFiles(t, "setup") {
			g.repo.WriteFile(rel, content)
		}
	}
	g.repo.Commit("sample python-fastapi service")
	g.repo.Git("push", "--quiet", "origin", gittest.DefaultBranch)
	g.repo.Git("branch", "--force", implementFeature, gittest.DefaultBranch)
	g.repo.Git("push", "--quiet", "--force", "origin", implementFeature)
	g.repo.Git("fetch", "--quiet", "origin")

	fl := &testFirstFlow{implementGit: g, t: t, env: &fakeTestEnv{}, py: &pytestFake{}, bodies: map[string]string{}}
	for _, key := range []string{"story-001", "story-002"} {
		raw, err := os.ReadFile(filepath.Join(testFirstFixtureDir, "approved-plan", key+".md"))
		mustProgress(t, err)
		fl.bodies[key] = string(raw)
	}
	repo, err := g.db.UpsertRepo(ctx, store.Repo{Path: g.repo.Dir, Forge: store.ForgeGitHub, Owner: implementParent.Owner, Name: implementParent.Repo, RemoteURL: "git@github.com:acme/api.git", BaseBranch: "main", FeaturePrefix: "lf", WorktreeRoot: filepath.Join(t.TempDir(), "w")})
	mustProgress(t, err)
	parent, err := g.db.GetOrCreateSession(ctx, repo, implementParent.Issue)
	mustProgress(t, err)
	_, err = g.db.FreezeSessionSlug(ctx, parent.ID, "feature", implementFeature)
	mustProgress(t, err)

	worktree, err := g.clone.WorktreeAdd(ctx, filepath.Join(t.TempDir(), "feature"), git.WorktreeAddOptions{Branch: implementFeature})
	mustProgress(t, err)
	fl.opts = Options{DB: g.db, TestEnv: fl.env.open}
	fl.coord = &implementRuntime{opts: fl.opts, parentRef: implementParent, generation: 1, definition: mustCaptureImplement(t),
		worktree: func() (*git.Worktree, error) { return worktree, nil },
		save:     fl.saver(worktree.Path(), "HEAD:refs/heads/"+implementFeature)}
	fl.coord.req.SessionID = parent.ID
	b := g.bindings
	fl.suite = &implementSuite{rt: &implementRuntime{}, bindings: &b, run: fl.py.run, seed: func() int64 { return 7 }}
	return fl
}

// saver commits a checkout's work and pushes it, as the run's save step does.
func (fl *testFirstFlow) saver(dir, refspec string) func(context.Context) (Result, error) {
	return func(context.Context) (Result, error) {
		fl.repo.GitIn(dir, "add", "--all")
		fl.repo.GitIn(dir, "commit", "--quiet", "--message", "save")
		fl.repo.GitIn(dir, "push", "--quiet", "origin", refspec)
		return Result{}, nil
	}
}

// enter records that the graph reached node and checks it is the node the
// captured graph routes the previous step's outcome to.
func (fl *testFirstFlow) route(from, outcome, want string) {
	fl.t.Helper()
	got, ok := graphexec.Decide(fl.coord.definition.Profile, from, outcome)
	if !ok || got != want {
		fl.t.Fatalf("the graph routes %s=%s to %q, want %q (trail %v)", from, outcome, got, want, fl.trail)
	}
}

// step runs a step handler for node, records node:outcome and returns the
// outcome with the output decoded into into.
func (fl *testFirstFlow) step(node string, fn implementStepFunc, into any) string {
	fl.t.Helper()
	res, err := fn(fl.t.Context(), fl.opts, ActivityRequest{Mode: agent.ModeImplement, Node: node})
	if err != nil {
		fl.t.Fatalf("%s: %v (trail %v)", node, err, fl.trail)
	}
	fl.trail = append(fl.trail, node+":"+res.Outcome)
	if into != nil {
		mustProgress(fl.t, json.Unmarshal(res.Output, into))
	}
	return res.Outcome
}

// agentStep records an agent node that succeeded after work.
func (fl *testFirstFlow) agentStep(node string, work func()) {
	fl.t.Helper()
	if work != nil {
		work()
	}
	fl.trail = append(fl.trail, node+":success")
}

// saved runs the tests-saved step of an agent node on the coordinator checkout.
func (fl *testFirstFlow) saved(node, source string) (string, testPrepOutput) {
	fl.t.Helper()
	var out testPrepOutput
	res, err := fl.coord.saveEngineerWork(fl.t.Context(), fl.opts, testPrepOutput{Generation: 1}, source)
	if err != nil {
		fl.t.Fatalf("%s: %v", node, err)
	}
	mustProgress(fl.t, json.Unmarshal(res.Output, &out))
	fl.trail = append(fl.trail, node+":"+res.Outcome)
	return res.Outcome, out
}

func (fl *testFirstFlow) checkout() string {
	fl.t.Helper()
	w, err := fl.coord.worktree()
	mustProgress(fl.t, err)
	return w.Path()
}

// prepare drives the coordinator's test preparation from tests_due to
// merge_gate in graph order and returns the env_prepare output.
func (fl *testFirstFlow) prepare(setup map[string]string, before func(dir string)) testPrepOutput {
	fl.t.Helper()
	if got := fl.step("tests_due", fl.coord.testsDue, nil); got != "due" {
		fl.t.Fatalf("tests_due = %s", got)
	}
	fl.route("tests_due", "due", "test_prepare")
	fl.agentStep("test_prepare", nil)
	fl.route("test_prepare", "success", "test_needs")
	// test_needs reads the test manager's retained answer from the graph
	// store; its recorded outcome routes to adoption.
	fl.trail = append(fl.trail, "test_needs:recorded")
	fl.route("test_needs", "recorded", "adoption")
	outcome := fl.step("adoption", fl.coord.adoption, nil)
	if outcome == "adopt" {
		fl.route("adoption", "adopt", "test_setup")
		fl.agentStep("test_setup", func() {
			if before != nil {
				before(fl.checkout())
			}
			writeTestFirstFiles(fl.t, fl.checkout(), setup)
		})
		fl.route("test_setup", "success", "test_setup_saved")
		if got, out := fl.saved("test_setup_saved", "test_setup"); got != "saved" {
			fl.t.Fatalf("test_setup_saved = %s %+v", got, out)
		}
		fl.route("test_setup_saved", "saved", "env_prepare")
	} else {
		fl.route("adoption", outcome, "env_prepare")
	}
	var env testPrepOutput
	built := fl.step("env_prepare", fl.coord.envPrepare, &env)
	fl.route("env_prepare", built, "merge_gate")
	return env
}

// mergeStory merges a story branch that carries product work and runs the
// after-merge suite, as merge -> suite_after_merge in the graph.
func (fl *testFirstFlow) mergeStory(key string) implementSuiteOutput {
	fl.t.Helper()
	fl.drive(key, store.ImplementDone, implementClock)
	res, out, err := fl.merge()
	if err != nil || res.Outcome != "merged" {
		fl.t.Fatalf("merge %s: %s %+v %v", key, res.Outcome, out, err)
	}
	fl.trail = append(fl.trail, "merge:merged")
	fl.route("merge", "merged", "suite_after_merge")
	var suite implementSuiteOutput
	res2, err := fl.suite.suite(fl.t.Context(), Options{}, fl.req())
	mustProgress(fl.t, err)
	mustProgress(fl.t, json.Unmarshal(res2.Output, &suite))
	fl.trail = append(fl.trail, "suite_after_merge:"+res2.Outcome)
	suite.State = res2.Outcome
	return suite
}

// storyWorker is one story's worker run on its own checkout of its branch.
type storyWorker struct {
	rt   *implementRuntime
	dir  string
	body string
	sui  *implementSuite
}

func (fl *testFirstFlow) worker(key string) *storyWorker {
	fl.t.Helper()
	ctx := fl.t.Context()
	fl.repo.Git("fetch", "--quiet", "origin")
	worktree, err := fl.clone.WorktreeAdd(ctx, filepath.Join(fl.t.TempDir(), key), git.WorktreeAddOptions{Branch: "lf/" + key, CreateFrom: "origin/" + implementFeature})
	mustProgress(fl.t, err)
	row := fl.row(key)
	open := func() (*git.Worktree, error) { return worktree, nil }
	rt := &implementRuntime{opts: fl.opts, parentRef: implementParent, generation: 1, worker: &row, definition: fl.coord.definition, worktree: open,
		save: fl.saver(worktree.Path(), "HEAD:refs/heads/lf/"+key)}
	return &storyWorker{rt: rt, dir: worktree.Path(), body: fl.bodies[key], sui: &implementSuite{rt: rt, run: fl.py.run, worktree: open}}
}

// storyTests runs story_tests for the worker on its own checkout.
func (fl *testFirstFlow) storyTests(w *storyWorker) (string, implementStoryTestsOutput) {
	fl.t.Helper()
	row, err := fl.db.GetImplementStory(fl.t.Context(), implementParent.String(), 1, w.rt.worker.Key)
	mustProgress(fl.t, err)
	res, err := w.sui.runStoryTests(fl.t.Context(), fl.opts, row, w.body)
	mustProgress(fl.t, err)
	var out implementStoryTestsOutput
	mustProgress(fl.t, json.Unmarshal(res.Output, &out))
	return res.Outcome, out
}

// engineerTests are the planned tests the fake test engineer writes for the
// approved plan: each fails until its story's product code exists.
func engineerTests() map[string]string {
	return map[string]string{
		"tests/test_tp_010_orders.py": "import pytest\n# requires: app/orders.py: def create_order\n\n\n@pytest.mark.state(\"initialized\")\ndef test_tp_010_posting_a_valid_order_stores_it(client):\n    assert client.post(\"/orders\", json={\"sku\": \"a\"}).status_code == 201\n",
		"tests/test_tp_011_cancel.py": "import pytest\n# requires: app/orders.py: def cancel_order\n\n\n@pytest.mark.state(\"initialized\")\ndef test_tp_011_cancelling_an_open_order_marks_it_cancelled(client):\n    assert client.post(\"/orders/1/cancel\").status_code == 200\n",
	}
}

// TP-010: on a repository without a state file, the first coordinator run
// goes tests_due -> test_prepare -> adoption=adopt -> test_setup before
// env_prepare. Existing tests resolve to the legacy state with a warning
// before adoption and stay green; afterwards the feature branch holds a state
// file declaring fresh and initialized, legacy initialized and adopted.
func TestTP010FirstRunAdoptsNamedStatesBeforeEnvironments(t *testing.T) {
	fl := newTestFirstFlow(t, false)
	var before testenv.CollectResult
	env := fl.prepare(testFirstFiles(t, "setup"), func(dir string) {
		file, err := testenv.LoadStateFileIfPresent(dir)
		mustProgress(t, err)
		if file != nil {
			t.Fatal("the repo-stateless fixture has a state file")
		}
		before, err = testenv.Collect(file, collectTestsIn(t, dir))
		mustProgress(t, err)
	})
	want := []string{"tests_due:due", "test_prepare:success", "test_needs:recorded", "adoption:adopt", "test_setup:success", "test_setup_saved:saved", "env_prepare:built"}
	if !slices.Equal(fl.trail, want) {
		t.Fatalf("trail = %v, want %v", fl.trail, want)
	}
	if len(before.Tests) != 2 || len(before.Warnings) != 2 {
		t.Fatalf("both existing tests resolve with a warning before adoption: %+v", before)
	}
	for _, r := range before.Tests {
		if !r.Legacy {
			t.Fatalf("an existing test resolves as legacy before adoption: %+v", r)
		}
	}
	if !slices.Equal(env.States, []string{"fresh", "initialized"}) || !slices.Equal(fl.env.requests, []string{"fresh", "initialized"}) || len(fl.env.leased) != 0 {
		t.Fatalf("env_prepare built and gave back every declared state: %+v requests=%v leased=%v", env, fl.env.requests, fl.env.leased)
	}

	// The adopted state file is on the feature branch on the origin.
	fresh, err := fl.clone.WorktreeAdd(t.Context(), filepath.Join(t.TempDir(), "check"), git.WorktreeAddOptions{Branch: "check", CreateFrom: "origin/" + implementFeature})
	mustProgress(t, err)
	file, err := testenv.LoadStateFile(fresh.Path())
	mustProgress(t, err)
	if !file.Adopted || file.LegacyState() != "initialized" || len(file.States) != 2 || file.States["fresh"].Name != "fresh" || file.States["initialized"].Name != "initialized" {
		t.Fatalf("the saved state file declares fresh and initialized, legacy initialized, adopted: %+v", file)
	}
	pre := *file
	pre.Adopted = false
	legacy, err := testenv.Collect(&pre, collectTestsIn(t, fresh.Path()))
	if err != nil || len(legacy.Tests) != 2 || legacy.Tests[0].State != "initialized" || !legacy.Tests[0].Legacy {
		t.Fatalf("before adoption existing tests run in the legacy state initialized: %+v %v", legacy, err)
	}
	if got := fl.step("adoption", fl.coord.adoption, nil); got != "adopted" {
		t.Fatalf("a second pass finds the repository adopted: %s", got)
	}

	// The existing tests stay green on the feature head.
	fl.ready()
	fl.pushStory("story-001", "app/orders.py", "def list_orders():\n    return []\n")
	suite := fl.mergeStory("story-001")
	if suite.State != "clean" || len(suite.Regressions) != 0 {
		t.Fatalf("the legacy tests stay green: %+v", suite)
	}
	tests := fl.suiteTests(suite.RunID)
	if len(tests) != 2 {
		t.Fatalf("the suite ran the two existing tests: %+v", tests)
	}
	for _, tc := range tests {
		if !tc.Green() {
			t.Fatalf("an existing test is not green: %+v", tc)
		}
	}
}

func (fl *testFirstFlow) suiteTests(runID int64) []store.ImplementSuiteTest {
	fl.t.Helper()
	tests, err := fl.db.ImplementSuiteTests(fl.t.Context(), runID)
	mustProgress(fl.t, err)
	return tests
}

// TP-012: with an approved plan whose stories carry test-plan lines, test
// preparation runs first, then env_prepare, then ready starts the workers and
// the same coordinator pass starts the test engineer. Its tests land red; a
// worker finishes only once its story's tests are green, holding its own
// environment copies in the hand-off.
func TestTP012TestEngineerRunsWithWorkersAndStoriesFinishOnlyGreen(t *testing.T) {
	fl := newTestFirstFlow(t, true)
	fl.prepare(nil, nil)
	coordinator(t, fl)
	want := []string{"tests_due:due", "test_prepare:success", "test_needs:recorded", "adoption:adopted", "env_prepare:built", "merge_gate:open", "merge:none", "ready:started", "engineer_due:due", "test_engineer:success", "test_engineer_saved:saved"}
	if !slices.Equal(fl.trail, want) {
		t.Fatalf("trail = %v, want %v", fl.trail, want)
	}
	if rows := []store.ImplementStory{fl.row("story-001"), fl.row("story-002")}; rows[0].State != store.ImplementRunning || rows[1].State != store.ImplementRunning {
		t.Fatalf("ready started both workers: %+v", rows)
	}

	w := fl.worker("story-001")
	ctx := t.Context()
	envFact, err := w.rt.storyEnvironment(ctx, w.body)
	mustProgress(t, err)
	if !envFact.Adopted || envFact.LegacyState != "initialized" || !slices.Equal(envFact.TPIDs, []string{"TP-010"}) || len(envFact.Copies) != 2 {
		t.Fatalf("the worker's test_environment holds its own copies: %+v", envFact)
	}
	for _, c := range envFact.Copies {
		if !fl.env.leased[c.ID] {
			t.Fatalf("copy %s is leased to the worker", c.ID)
		}
	}

	// Before the product code exists the planned test is red, and red is not done.
	if got, out := fl.storyTests(w); got != "red" || len(out.Failing) != 1 || !strings.Contains(out.Failing[0], "tp_010") {
		t.Fatalf("story_tests before code = %s %+v", got, out)
	}
	fl.route("story_tests", "red", "budget")
	if row := fl.row("story-001"); row.State != store.ImplementRunning || row.Attempts != 1 {
		t.Fatalf("a red story is not done and counts an attempt: %+v", row)
	}

	// The worker writes product code only; scope keeps it and the tests go green.
	writeTestFirstFiles(t, w.dir, map[string]string{"app/orders.py": "def create_order(sku):\n    return {\"sku\": sku}\n"})
	if res, err := w.rt.scope(ctx, fl.opts, ActivityRequest{}); err != nil || res.Outcome != "kept" {
		t.Fatalf("a product-only change is kept: %+v %v", res, err)
	}
	if got, out := fl.storyTests(w); got != "green" || out.Selected != 1 || out.Selector != "tp_010" {
		t.Fatalf("story_tests after code = %s %+v", got, out)
	}
	fl.route("story_tests", "green", "story_done")
	if res, err := w.rt.storyDone(ctx, fl.opts, ActivityRequest{}); err != nil || res.Outcome != "done" {
		t.Fatalf("story_done = %+v %v", res, err)
	}
	if row := fl.row("story-001"); row.State != store.ImplementDone {
		t.Fatalf("the green story is done: %+v", row)
	}
	w.rt.releaseCopies(ctx)
	if len(fl.env.leased) != 0 {
		t.Fatalf("the story's copies are given back: %v", fl.env.leased)
	}
}

// coordinator drives merge_gate -> merge -> ready -> engineer_due ->
// test_engineer -> test_engineer_saved on the prepared feature branch.
func coordinator(t *testing.T, fl *testFirstFlow) {
	t.Helper()
	gate := fl.step("merge_gate", func(ctx context.Context, opts Options, a ActivityRequest) (ActivityResult, error) {
		return fl.suite.mergeGate(ctx, Options{}, fl.req())
	}, nil)
	fl.route("merge_gate", gate, "merge")
	res, _, err := fl.merge()
	mustProgress(t, err)
	fl.trail = append(fl.trail, "merge:"+res.Outcome)
	fl.route("merge", res.Outcome, "ready")
	res, _ = fl.ready()
	fl.trail = append(fl.trail, "ready:"+res.Outcome)
	fl.route("ready", res.Outcome, "engineer_due")
	due := fl.step("engineer_due", fl.coord.engineerDue, nil)
	fl.route("engineer_due", due, "test_engineer")
	fl.agentStep("test_engineer", func() { writeTestFirstFiles(t, fl.checkout(), engineerTests()) })
	fl.route("test_engineer", "success", "test_engineer_saved")
	if got, out := fl.saved("test_engineer_saved", "test_engineer"); got != "saved" || len(out.Files) != 2 {
		t.Fatalf("test_engineer_saved = %s %+v", got, out)
	}
	fl.route("test_engineer_saved", "saved", "await")
}

// TP-X02 (stories 002 and 003): on the repo-stateless fixture the first run's
// setup adopts named states and builds them, the existing tests run as legacy
// tests, and a normal story merge then runs a clean after-merge suite. Nothing
// is red on day one and the merge gate stays open.
func TestTPX02FirstRunSetupThenLegacyThenCleanMerge(t *testing.T) {
	fl := newTestFirstFlow(t, false)
	if env := fl.prepare(testFirstFiles(t, "setup"), nil); !slices.Equal(env.States, []string{"fresh", "initialized"}) {
		t.Fatalf("the first run builds the adopted states: %+v", env)
	}
	fl.ready()
	gate := fl.step("merge_gate", func(context.Context, Options, ActivityRequest) (ActivityResult, error) {
		return fl.suite.mergeGate(t.Context(), Options{}, fl.req())
	}, nil)
	fl.route("merge_gate", gate, "merge")
	fl.pushStory("story-001", "app/orders.py", "def list_orders():\n    return []\n")
	for _, key := range []string{"story-001"} {
		suite := fl.mergeStory(key)
		if suite.State != "clean" || len(suite.Regressions) != 0 || len(suite.Flaky) != 0 {
			t.Fatalf("the merge of %s runs a clean suite: %+v", key, suite)
		}
		for _, tc := range fl.suiteTests(suite.RunID) {
			if !tc.Green() || tc.Regression {
				t.Fatalf("nothing is red on day one: %+v", tc)
			}
		}
	}
	fl.route("suite_after_merge", "clean", "merge_gate")
	if got := fl.step("merge_gate", func(context.Context, Options, ActivityRequest) (ActivityResult, error) {
		return fl.suite.mergeGate(t.Context(), Options{}, fl.req())
	}, nil); got != "open" {
		t.Fatalf("the gate stays open after a clean suite: %s (trail %v)", got, fl.trail)
	}
}

// TP-X01 (stories 001, 002 and 003), Implement half: an approved two-story plan
// with test-plan lines on the repo-stateless fixture gets its environments
// built, the test engineer's tests land red, both workers turn them green, and
// the after-merge suites are clean with every (Auto) criterion's TP entry
// passing in the recorded suite results.
func TestTPX01ApprovedTestPlanEndsInACleanSuiteWithEveryPlannedTestGreen(t *testing.T) {
	fl := newTestFirstFlow(t, false)
	if env := fl.prepare(testFirstFiles(t, "setup"), nil); len(env.States) != 2 {
		t.Fatalf("environments built: %+v", env)
	}
	coordinator(t, fl)
	product := map[string]string{
		"story-001": "def create_order(sku):\n    return {\"sku\": sku}\n",
		"story-002": "def cancel_order(order_id):\n    return {\"id\": order_id, \"state\": \"cancelled\"}\n",
	}
	var last implementSuiteOutput
	for _, key := range []string{"story-001", "story-002"} {
		w := fl.worker(key)
		if got, out := fl.storyTests(w); got != "red" {
			t.Fatalf("%s: the planned tests are red before code: %s %+v", key, got, out)
		}
		// The worker writes product code only, next to what earlier
		// stories merged into app/orders.py.
		existing, _ := os.ReadFile(filepath.Join(w.dir, "app", "orders.py"))
		writeTestFirstFiles(t, w.dir, map[string]string{"app/orders.py": string(existing) + product[key]})
		if res, err := w.rt.scope(t.Context(), fl.opts, ActivityRequest{}); err != nil || res.Outcome != "kept" {
			t.Fatalf("%s: scope = %+v %v", key, res, err)
		}
		if got, out := fl.storyTests(w); got != "green" {
			t.Fatalf("%s: the planned tests are green after code: %s %+v", key, got, out)
		}
		if res, err := w.rt.storyDone(t.Context(), fl.opts, ActivityRequest{}); err != nil || res.Outcome != "done" {
			t.Fatalf("%s: story_done = %+v %v", key, res, err)
		}
		w.rt.releaseCopies(t.Context())
		last = fl.mergeStory(key)
		if last.State != "clean" || len(last.Regressions) != 0 {
			t.Fatalf("%s: the after-merge suite is clean: %+v", key, last)
		}
	}
	tests := fl.suiteTests(last.RunID)
	for key, body := range fl.bodies {
		if !strings.Contains(body, "(Auto)") {
			t.Fatalf("%s carries no (Auto) criterion", key)
		}
		for _, id := range testscope.StoryTPIDs(body) {
			token := testscope.TPToken(id)
			if !slices.ContainsFunc(tests, func(tc store.ImplementSuiteTest) bool { return carriesToken(tc.TestID, []string{token}) && tc.Green() }) {
				t.Fatalf("%s: %s has no passing test in the recorded suite: %+v", key, id, tests)
			}
		}
	}
	if len(fl.env.leased) != 0 {
		t.Fatalf("every copy is given back: %v", fl.env.leased)
	}
}
