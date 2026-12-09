package turn

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/bugchecks"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/junitxml"
	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/testenv"
	"github.com/cloudvane/litefactory/internal/testscope"
)

// The environment the factory sets for every suite and story-test command.
// Stacks honour them; a recipe cannot name them.
const (
	suiteEnvJUnit    = "LF_JUNIT_XML"
	suiteEnvSeed     = "LF_TEST_SEED"
	suiteEnvSelect   = "LF_TEST_SELECT"
	suiteEnvParallel = "LF_TEST_PARALLEL"
)

const (
	// suiteRecipePath is the check recipe of a checkout.
	suiteRecipePath = ".litefactory/bug-checks.yaml"
	// maxSuiteRecipeBytes and maxJUnitBytes bound what a suite reads.
	maxSuiteRecipeBytes = 1 << 20
	maxJUnitBytes       = 64 << 20
	// maxSuiteListed bounds the tests a result or a report names.
	maxSuiteListed = 40
	// suiteFlakyNote marks a test that failed and passed on the rerun.
	suiteFlakyNote = "possibly flaky: it was not green on the first run and passed on the rerun of the same commit"
	// suiteQuarantinePrefix starts the note of an actively quarantined test
	// that was not green: its failure stops no merge.
	suiteQuarantinePrefix = "quarantined until "
)

// ImplementSuiteRunner runs one recipe command in a checkout. env holds the
// factory's NAME=value pairs for this invocation and writable the directories
// outside the checkout the command may write, such as where its JUnit report
// goes.
type ImplementSuiteRunner func(ctx context.Context, worktree string, command config.BugCheckCommand, env, writable []string) bugchecks.CommandResult

// implementSuite runs the tests of an Implement job: the full suite on the
// feature branch after each merge and a story's planned tests in its worker's
// worktree. Unset fields come from the run.
type implementSuite struct {
	rt *implementRuntime
	// bindings overrides the run's Implement bindings.
	bindings *ImplementBindings
	// run overrides the check sandbox.
	run ImplementSuiteRunner
	// stack overrides the run's stack profile.
	stack *config.ResolvedStackProfile
	// seed overrides the random-order seed.
	seed func() int64
	// worktree overrides the worker's checkout.
	worktree func() (*git.Worktree, error)
}

// suiteSteps are the test steps of the coordinator or of a story worker.
func (rt *implementRuntime) suiteSteps(coordinator bool) []implementStep {
	s := &implementSuite{rt: rt}
	if !coordinator {
		return []implementStep{{graphexec.ImplementStoryTestsSpec(), s.storyTests}}
	}
	return []implementStep{
		{graphexec.ImplementMergeGateSpec(), s.mergeGate},
		{graphexec.ImplementSuiteSpec(), s.suite},
		{graphexec.ImplementRegressionSpec(), s.regression},
	}
}

func (s *implementSuite) bind(ctx context.Context, opts Options, req ActivityRequest) (ImplementBindings, ImplementAuthority, error) {
	var b ImplementBindings
	if s.bindings != nil {
		b = *s.bindings
	} else {
		var err error
		if b, err = s.rt.bindings(); err != nil {
			return ImplementBindings{}, ImplementAuthority{}, err
		}
	}
	a, err := b.bind(ctx, opts, req)
	return b, a, err
}

func (s *implementSuite) stackProfile() *config.ResolvedStackProfile {
	if s.stack != nil || s.rt == nil || s.rt.definition == nil {
		return s.stack
	}
	return s.rt.definition.StackProfile
}

func (s *implementSuite) newSeed() int64 {
	if s.seed != nil {
		return s.seed()
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1<<31-1))
	if err != nil {
		return 1
	}
	return n.Int64() + 1
}

// runner returns the command runner, or the reason no command can run.
func (s *implementSuite) runner(opts Options) (ImplementSuiteRunner, string) {
	if s.run != nil {
		return s.run, ""
	}
	if opts.MCP == nil {
		return nil, "the check sandbox is not configured"
	}
	isolation, err := opts.MCP.BugChecksIsolation.WithStackProfile(s.stackProfile())
	if err != nil {
		return nil, "stack.environment: retained configuration is invalid"
	}
	if err := isolation.Validate(); err != nil {
		return nil, "the check sandbox is unavailable: " + err.Error()
	}
	return func(ctx context.Context, worktree string, command config.BugCheckCommand, env, writable []string) bugchecks.CommandResult {
		return isolation.WithInvocation(env, writable).RunFresh(ctx, worktree, command, nil)
	}, ""
}

// suiteAttempt is what one run of the recipe's full phase observed.
type suiteAttempt struct {
	cases map[string]junitxml.Case
	// cannot is why the run produced no usable result; empty when it did.
	cannot string
}

// runFullPhase runs every full-phase command of the recipe in dir, each with
// its own JUnit report, and merges the reports. A command that cannot run, a
// failed command without a report or an unreadable report means the suite
// cannot run. A failing test is a result, not a refusal, so
// every command runs.
func (s *implementSuite) runFullPhase(ctx context.Context, opts Options, dir string, recipeRaw []byte, recipeErr error, env func(junit string) []string) (suiteAttempt, error) {
	switch {
	case errors.Is(recipeErr, git.ErrBugCheckRecipe) || errors.Is(recipeErr, os.ErrNotExist):
		return suiteAttempt{cannot: "the checkout has no build check recipe"}, nil
	case recipeErr != nil:
		return suiteAttempt{}, fmt.Errorf("read build check recipe: %w", recipeErr)
	}
	recipe, err := config.ParseBugCheckRecipe(recipeRaw)
	if err != nil {
		return suiteAttempt{cannot: "the build check recipe is invalid: " + clipText(err.Error(), 300)}, nil
	}
	commands := recipe.Phases.Full.Commands
	if len(commands) == 0 {
		return suiteAttempt{cannot: "the recipe declares no full-phase command"}, nil
	}
	run, reason := s.runner(opts)
	if run == nil {
		return suiteAttempt{cannot: reason}, nil
	}
	tmp, err := os.MkdirTemp("", "lf-implement-suite-")
	if err != nil {
		return suiteAttempt{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return suiteAttempt{}, err
	}
	out := suiteAttempt{cases: map[string]junitxml.Case{}}
	for i, command := range commands {
		command, err := pinnedStackCommand(s.stackProfile(), command)
		if err != nil {
			return suiteAttempt{cannot: err.Error()}, nil
		}
		junit := filepath.Join(tmp, fmt.Sprintf("junit-%d.xml", i))
		result := run(ctx, dir, command, env(junit), []string{tmp})
		if err := ctx.Err(); err != nil {
			return suiteAttempt{}, err
		}
		name := strings.Join(command.Argv, " ")
		switch {
		case result.Outcome == "passed" && result.CleanupConfirmed && result.CaptureComplete && result.Exit != nil && *result.Exit == 0:
		case result.Outcome == "failed" && result.CleanupConfirmed:
		default:
			why := strings.TrimSpace(result.Reason)
			if why == "" {
				why = "it ended without a confirmed exit"
			}
			return suiteAttempt{cannot: fmt.Sprintf("command `%s` could not run: %s", clipText(name, 200), clipText(why, 300))}, nil
		}
		cases, err := readJUnit(tmp, filepath.Base(junit))
		switch {
		case errors.Is(err, os.ErrNotExist) && result.Outcome == "passed":
			continue
		case errors.Is(err, os.ErrNotExist):
			return suiteAttempt{cannot: fmt.Sprintf("command `%s` failed without writing a JUnit report", clipText(name, 200))}, nil
		case err != nil:
			return suiteAttempt{cannot: fmt.Sprintf("the JUnit report of command `%s` could not be read: %s", clipText(name, 200), clipText(err.Error(), 300))}, nil
		}
		for _, c := range cases {
			if old, ok := out.cases[c.ID]; !ok || worse(c.Status, old.Status) {
				out.cases[c.ID] = c
			}
		}
	}
	// Every command passed. A stack that writes no JUnit report gives no
	// per-test results; a test that was green before then counts as missing.
	return out, nil
}

func worse(a, b string) bool {
	order := []string{junitxml.Skipped, junitxml.Passed, junitxml.Failed, junitxml.Error}
	return slices.Index(order, a) > slices.Index(order, b)
}

func readJUnit(dir, name string) ([]junitxml.Case, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxJUnitBytes {
		return nil, errors.New("the report is not a regular file within the size bound")
	}
	return junitxml.Parse(io.LimitReader(f, maxJUnitBytes))
}

// readCheckoutRecipe reads the recipe of a checkout from the tested commit
// when the checkout is a git scratch tree, otherwise from its files.
func readCheckoutRecipe(ctx context.Context, scratch ImplementScratch) ([]byte, error) {
	if gated, ok := scratch.(gatedScratch); ok {
		scratch = gated.ImplementScratch
	}
	if tree, ok := scratch.(*gitScratch); ok {
		return tree.wt.ReadBugCheckRecipe(ctx, tree.head)
	}
	root, err := os.OpenRoot(scratch.Path())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(suiteRecipePath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSuiteRecipeBytes {
		return nil, git.ErrBugCheckRecipe
	}
	return root.ReadFile(suiteRecipePath)
}

// implementSuiteOutput is the result of a suite run.
type implementSuiteOutput struct {
	RunID       int64    `json:"run_id,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	Story       string   `json:"story,omitempty"`
	Seed        int64    `json:"seed,omitempty"`
	State       string   `json:"state"`
	Reason      string   `json:"reason,omitempty"`
	Regressions []string `json:"regressions,omitempty"`
	Flaky       []string `json:"possibly_flaky,omitempty"`
	LastGreen   string   `json:"last_green_commit,omitempty"`
	Replayed    bool     `json:"replayed,omitempty"`
}

// suite runs the full suite on the feature head and compares it with the
// latest clean suite of the generation. Returns
//
//	clean       no test that was green is now failing, erroring or missing
//	regression  such a test was confirmed by one rerun, or the suite could
//	            not run
//	flaky       clean, but a test that was green failed and passed on the
//	            rerun and is not quarantined yet
//	retry       another suite holds the lock; nothing ran
//
// A test under an active quarantine still runs; its failure is no regression.
// A suite already recorded on the same feature head is returned unchanged,
// with the flaky outcome while one of its possibly flaky tests is still not
// quarantined.
func (s *implementSuite) suite(ctx context.Context, opts Options, req ActivityRequest) (res ActivityResult, err error) {
	b, a, err := s.bind(ctx, opts, req)
	if err != nil {
		return ActivityResult{}, err
	}
	parent := a.Parent.String()
	unlock, err := b.DB.LockSuite(ctx, b.LockDir)
	if errors.Is(err, store.ErrSuiteBusy) {
		return implementResult("retry", implementSuiteOutput{State: "retry", Reason: "another suite is running"})
	}
	if err != nil {
		return ActivityResult{}, fmt.Errorf("implement suite lock: %w", err)
	}
	defer func() { err = errors.Join(err, unlock()) }()

	scratch, err := b.Repo.Begin(ctx, a.IntegrationBranch)
	if err != nil {
		return ActivityResult{}, fmt.Errorf("prepare suite checkout: %w", err)
	}
	defer func() {
		if closeErr := scratch.Close(context.WithoutCancel(ctx)); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("discard suite checkout: %w", closeErr))
		}
	}()
	commit := scratch.Head()
	quarantined, err := activeQuarantines(ctx, b.DB, parent, b.now(opts))
	if err != nil {
		return ActivityResult{}, err
	}
	if latest, err := b.DB.LatestImplementSuiteRun(ctx, parent, a.Generation); err == nil && latest.Commit == commit {
		out, err := s.describe(ctx, b.DB, latest)
		if err != nil {
			return ActivityResult{}, err
		}
		out.Replayed = true
		return s.suiteResult(ctx, b.DB, latest, out, quarantined)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}

	rows, err := b.DB.ListImplementStories(ctx, parent, a.Generation)
	if err != nil {
		return ActivityResult{}, err
	}
	story := ""
	for _, r := range rows {
		if r.MergeCommit == commit {
			story = r.Key
		}
	}
	baseline, err := b.DB.LatestCleanImplementSuiteRun(ctx, parent, a.Generation)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}
	green := map[string]bool{}
	if baseline.ID != 0 {
		tests, err := b.DB.ImplementSuiteTests(ctx, baseline.ID)
		if err != nil {
			return ActivityResult{}, err
		}
		for _, t := range tests {
			// A quarantined test stays tracked, so its failure after the
			// quarantine expired is a regression again.
			if t.Green() || strings.HasPrefix(t.Note, suiteQuarantinePrefix) {
				green[t.TestID] = true
			}
		}
	}

	started := b.now(opts)
	seed := s.newSeed()
	recipe, recipeErr := readCheckoutRecipe(ctx, scratch)
	env := func(junit string) []string {
		return []string{suiteEnvJUnit + "=" + junit, suiteEnvSeed + "=" + strconv.FormatInt(seed, 10), suiteEnvParallel + "=auto"}
	}
	first, err := s.runFullPhase(ctx, opts, scratch.Path(), recipe, recipeErr, env)
	if err != nil {
		return ActivityResult{}, err
	}
	run := store.ImplementSuiteRun{Parent: parent, Generation: a.Generation, Commit: commit, StoryKey: story, Seed: seed, State: store.ImplementSuiteClean, BaselineRunID: baseline.ID, StartedAt: started}
	var tests []store.ImplementSuiteTest
	if first.cannot != "" {
		run.State, run.Reason = store.ImplementSuiteRegression, clipText("the suite could not run: "+first.cannot, 1000)
	} else {
		tests = suiteTests(first.cases, green, quarantined)
		var candidates []int
		for i, t := range tests {
			if t.Regression {
				candidates = append(candidates, i)
			}
		}
		if len(candidates) > 0 {
			run.Reran = true
			second, err := s.runFullPhase(ctx, opts, scratch.Path(), recipe, recipeErr, env)
			if err != nil {
				return ActivityResult{}, err
			}
			for _, i := range candidates {
				switch {
				case second.cannot != "":
					tests[i].Note = "the rerun could not run"
				default:
					tests[i].RerunStatus = caseStatus(second.cases, tests[i].TestID)
					if tests[i].RerunStatus == store.ImplementTestPassed {
						tests[i].Regression, tests[i].Note = false, suiteFlakyNote
					}
				}
			}
			if slices.ContainsFunc(tests, func(t store.ImplementSuiteTest) bool { return t.Regression }) {
				run.State = store.ImplementSuiteRegression
				run.Reason = "tests that were green are no longer green"
				if second.cannot != "" {
					run.Reason += "; the confirming rerun could not run: " + clipText(second.cannot, 600)
				}
			}
		}
	}
	run.FinishedAt = b.now(opts)
	recorded, err := b.DB.RecordImplementSuiteRun(context.WithoutCancel(ctx), run, tests)
	if err != nil {
		return ActivityResult{}, err
	}
	out, err := s.describe(ctx, b.DB, recorded)
	if err != nil {
		return ActivityResult{}, err
	}
	if opts.Logger != nil && len(out.Flaky) > 0 {
		opts.Logger.Warn("implement suite found possibly flaky tests", "parent", parent, "commit", commit, "seed", seed, "tests", strings.Join(out.Flaky, ", "))
	}
	return s.suiteResult(ctx, b.DB, recorded, out, quarantined)
}

// suiteResult is the outcome of a recorded run: its state, or flaky for a
// clean run with a possibly flaky test that is not quarantined yet.
func (s *implementSuite) suiteResult(ctx context.Context, db *store.DB, run store.ImplementSuiteRun, out implementSuiteOutput, quarantined map[string]store.ImplementQuarantine) (ActivityResult, error) {
	if run.State != store.ImplementSuiteClean {
		return implementResult(run.State, out)
	}
	tests, err := db.ImplementSuiteTests(ctx, run.ID)
	if err != nil {
		return ActivityResult{}, err
	}
	for _, t := range tests {
		if _, ok := quarantined[t.TestID]; t.Note == suiteFlakyNote && !ok {
			out.State = "flaky"
			return implementResult("flaky", out)
		}
	}
	return implementResult(run.State, out)
}

// activeQuarantines maps every test under an active quarantine of the parent
// to the quarantine that lasts longest.
func activeQuarantines(ctx context.Context, db *store.DB, parent string, now time.Time) (map[string]store.ImplementQuarantine, error) {
	rows, err := db.ActiveImplementQuarantines(ctx, parent, now)
	if err != nil {
		return nil, err
	}
	out := map[string]store.ImplementQuarantine{}
	for _, q := range rows {
		if old, ok := out[q.TestID]; !ok || q.ExpiresAt.After(old.ExpiresAt) {
			out[q.TestID] = q
		}
	}
	return out, nil
}

// quarantineNote is the note of a quarantined test that was not green.
func quarantineNote(q store.ImplementQuarantine) string {
	return clipText(suiteQuarantinePrefix+q.ExpiresAt.UTC().Format(time.RFC3339)+", issue "+q.Issue, 1000)
}

// suiteTests turns the cases of a run into stored results. A test that was
// green in the baseline and now fails, errors or is missing is a candidate
// regression; one that was never green blocks nothing. A test under an active
// quarantine that is not green is no regression; its note names the
// quarantine.
func suiteTests(cases map[string]junitxml.Case, green map[string]bool, quarantined map[string]store.ImplementQuarantine) []store.ImplementSuiteTest {
	var tests []store.ImplementSuiteTest
	mark := func(t store.ImplementSuiteTest) store.ImplementSuiteTest {
		if q, ok := quarantined[t.TestID]; ok && (t.Status == store.ImplementTestFailed || t.Status == store.ImplementTestError || t.Status == store.ImplementTestMissing) {
			t.Regression, t.Note = false, quarantineNote(q)
		}
		return t
	}
	for id, c := range cases {
		if id == "" || len(id) > store.MaxImplementSuiteTestID {
			continue
		}
		status := c.Status
		tests = append(tests, mark(store.ImplementSuiteTest{TestID: id, Status: status, Regression: green[id] && (status == store.ImplementTestFailed || status == store.ImplementTestError)}))
	}
	for id := range green {
		if _, ok := cases[id]; !ok {
			tests = append(tests, mark(store.ImplementSuiteTest{TestID: id, Status: store.ImplementTestMissing, Regression: true}))
		}
	}
	slices.SortFunc(tests, func(x, y store.ImplementSuiteTest) int { return strings.Compare(x.TestID, y.TestID) })
	if len(tests) > store.MaxImplementSuiteTests {
		tests = tests[:store.MaxImplementSuiteTests]
	}
	return tests
}

func caseStatus(cases map[string]junitxml.Case, id string) string {
	c, ok := cases[id]
	if !ok {
		return store.ImplementTestMissing
	}
	return c.Status
}

// describe renders a recorded run as the step's output.
func (s *implementSuite) describe(ctx context.Context, db *store.DB, run store.ImplementSuiteRun) (implementSuiteOutput, error) {
	out := implementSuiteOutput{RunID: run.ID, Commit: run.Commit, Story: run.StoryKey, Seed: run.Seed, State: run.State, Reason: run.Reason}
	tests, err := db.ImplementSuiteTests(ctx, run.ID)
	if err != nil {
		return implementSuiteOutput{}, err
	}
	for _, t := range tests {
		switch {
		case t.Regression && len(out.Regressions) < maxSuiteListed:
			out.Regressions = append(out.Regressions, clipText(t.TestID, 300))
		case t.Note == suiteFlakyNote && len(out.Flaky) < maxSuiteListed:
			out.Flaky = append(out.Flaky, clipText(t.TestID, 300))
		}
	}
	if run.BaselineRunID != 0 {
		base, err := db.GetImplementSuiteRun(ctx, run.BaselineRunID)
		if err != nil {
			return implementSuiteOutput{}, err
		}
		out.LastGreen = base.Commit
	}
	return out, nil
}

// implementGateOutput is the result of the merge gate.
type implementGateOutput struct {
	Gate   string `json:"gate"`
	RunID  int64  `json:"run_id,omitempty"`
	Commit string `json:"commit,omitempty"`
	Head   string `json:"head,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// mergeGate decides whether merges may go on. Returns
//
//	open     the latest suite of the generation was clean, or none ran yet, or
//	         every test its regression names is quarantined now
//	stopped  the latest suite found a regression on the current feature head
//	recheck  the latest suite found a regression and the feature head moved,
//	         or a merge on the current head has no suite yet
func (s *implementSuite) mergeGate(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	b, a, err := s.bind(ctx, opts, req)
	if err != nil {
		return ActivityResult{}, err
	}
	parent := a.Parent.String()
	latest, err := b.DB.LatestImplementSuiteRun(ctx, parent, a.Generation)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}
	rows, err := b.DB.ListImplementStories(ctx, parent, a.Generation)
	if err != nil {
		return ActivityResult{}, err
	}
	var unsuited []string
	for _, r := range rows {
		if r.State != store.ImplementMerged || r.MergeCommit == "" {
			continue
		}
		tested, err := b.DB.ImplementSuiteRunOnCommit(ctx, parent, a.Generation, r.MergeCommit)
		if err != nil {
			return ActivityResult{}, err
		}
		if !tested {
			unsuited = append(unsuited, r.MergeCommit)
		}
	}
	regression := latest.State == store.ImplementSuiteRegression
	quarantinedAll := false
	if regression {
		if quarantinedAll, err = regressionQuarantined(ctx, b.DB, latest, b.now(opts)); err != nil {
			return ActivityResult{}, err
		}
		regression = !quarantinedAll
	}
	if !regression && len(unsuited) == 0 {
		out := implementGateOutput{Gate: "open", RunID: latest.ID, Commit: latest.Commit}
		if quarantinedAll {
			out.Reason = "every test the latest suite's regression names is quarantined"
		}
		return implementResult("open", out)
	}
	head, err := featureHead(ctx, b.Repo, a.IntegrationBranch)
	if err != nil {
		return ActivityResult{}, err
	}
	out := implementGateOutput{RunID: latest.ID, Commit: latest.Commit, Head: head}
	switch {
	case regression && head == latest.Commit:
		out.Gate, out.Reason = "stopped", "the latest suite found a regression on the current feature head"
	case regression:
		out.Gate, out.Reason = "recheck", "the feature head moved since the suite that found a regression"
	case slices.Contains(unsuited, head):
		out.Gate, out.Reason = "recheck", "the merge on the current feature head has no suite yet"
	default:
		out.Gate = "open"
	}
	return implementResult(out.Gate, out)
}

// regressionQuarantined reports whether a regression run names regressed
// tests and every one of them is under an active quarantine now. A suite
// that could not run names none.
func regressionQuarantined(ctx context.Context, db *store.DB, run store.ImplementSuiteRun, now time.Time) (bool, error) {
	tests, err := db.ImplementSuiteTests(ctx, run.ID)
	if err != nil {
		return false, err
	}
	quarantined, err := activeQuarantines(ctx, db, run.Parent, now)
	if err != nil {
		return false, err
	}
	regressed := 0
	for _, t := range tests {
		if !t.Regression {
			continue
		}
		if _, ok := quarantined[t.TestID]; !ok {
			return false, nil
		}
		regressed++
	}
	return regressed > 0, nil
}

// featureHead reads the current head of the integration branch.
func featureHead(ctx context.Context, repo ImplementRepo, branch string) (head string, err error) {
	scratch, err := repo.Begin(ctx, branch)
	if err != nil {
		return "", fmt.Errorf("read the feature head: %w", err)
	}
	defer func() { err = errors.Join(err, scratch.Close(context.WithoutCancel(ctx))) }()
	return scratch.Head(), nil
}

// implementRegressionMarker identifies the one regression report of a suite run.
func implementRegressionMarker(parent string, runID int64) string {
	return fmt.Sprintf("%simplement-regression task=%s run=%d -->", report.MarkerPrefix, parent, runID)
}

// regression posts the report of the failure that reached the owner on the
// parent: the latest suite's regression, or the possibly flaky suite or the
// failed nightly run whose triage routed here, with the tests, the last green
// commit, the merge that broke it, the seeds, the step that stopped and the
// test manager's verdict. A run already reported is not posted again.
func (s *implementSuite) regression(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	b, a, err := s.bind(ctx, opts, req)
	if err != nil {
		return ActivityResult{}, err
	}
	parent := a.Parent.String()
	origin, extra, err := s.triageContext(ctx, b.DB, req, a.Generation)
	if err != nil {
		return ActivityResult{}, err
	}
	if origin.Source == triageNightly {
		return s.nightlyReport(ctx, b, a, origin.NightlyID, extra)
	}
	var run store.ImplementSuiteRun
	if origin.RunID > 0 {
		run, err = b.DB.GetImplementSuiteRun(ctx, origin.RunID)
	} else {
		run, err = b.DB.LatestImplementSuiteRun(ctx, parent, a.Generation)
	}
	if errors.Is(err, store.ErrNotFound) || err == nil && run.State != store.ImplementSuiteRegression && origin.RunID == 0 {
		return implementResult("published", map[string]any{"posted": false, "reason": "the latest suite found no regression"})
	}
	if err != nil {
		return ActivityResult{}, err
	}
	if !run.ReportedAt.IsZero() {
		return implementResult("published", map[string]any{"posted": false, "run_id": run.ID, "reason": "the regression was already reported"})
	}
	repo := github.RepoFromRef(a.Parent)
	marker := implementRegressionMarker(parent, run.ID)
	found, err := s.findReport(ctx, b, repo, a.Parent.Issue, marker)
	if err != nil {
		return ActivityResult{}, err
	}
	var commentID int64
	if !found {
		text, err := s.reportText(ctx, b.DB, a, run)
		if err != nil {
			return ActivityResult{}, err
		}
		text += extra
		body, err := b.Redactor.Apply(ctx, marker+"\n\n"+text, github.CommentSizeLimit)
		if err != nil {
			return ActivityResult{}, fmt.Errorf("render regression report: %w", err)
		}
		if body.Truncated() {
			return ActivityResult{}, errors.New("regression report was truncated")
		}
		posted, err := postTicketNotice(ctx, b.Forge, marker, parent, 0, repo, a.Parent.Issue, body)
		if err != nil {
			return ActivityResult{}, fmt.Errorf("post regression report: %w", err)
		}
		commentID = posted.ID
	}
	if err := b.DB.MarkImplementSuiteReported(ctx, run.ID, b.now(opts)); err != nil {
		return ActivityResult{}, err
	}
	return implementResult("published", map[string]any{"posted": !found, "run_id": run.ID, "comment_id": commentID})
}

func (s *implementSuite) findReport(ctx context.Context, b ImplementBindings, repo github.Repo, issue int, marker string) (bool, error) {
	for page := 1; page > 0 && page <= implementCommentPages; {
		got, err := b.Forge.ListCommentsPage(ctx, repo, issue, page, implementCommentLimit)
		if err != nil {
			return false, fmt.Errorf("look for regression report: %w", err)
		}
		for _, c := range got.Comments {
			if exactProgressMarker(c.Body, marker) {
				return true, nil
			}
		}
		page = got.NextPage
	}
	return false, nil
}

// reportText is the factual regression report of a run.
func (s *implementSuite) reportText(ctx context.Context, db *store.DB, a ImplementAuthority, run store.ImplementSuiteRun) (string, error) {
	tests, err := db.ImplementSuiteTests(ctx, run.ID)
	if err != nil {
		return "", err
	}
	var w strings.Builder
	if run.State == store.ImplementSuiteRegression {
		fmt.Fprintf(&w, "The full suite on `%s` found a regression at commit `%s`, so no further story is merged until a suite on a newer feature head is clean.\n\n", a.IntegrationBranch, report.ShortCommit(run.Commit))
	} else {
		fmt.Fprintf(&w, "The full suite on `%s` found possibly flaky tests at commit `%s`, and their triage did not settle them.\n\n", a.IntegrationBranch, report.ShortCommit(run.Commit))
	}
	if run.StoryKey != "" {
		fmt.Fprintf(&w, "- Merge that broke it: %s, merge commit `%s`\n", run.StoryKey, run.Commit)
	} else {
		fmt.Fprintf(&w, "- Merge that broke it: no story merge; the tested feature head is `%s`\n", run.Commit)
	}
	if run.BaselineRunID != 0 {
		base, err := db.GetImplementSuiteRun(ctx, run.BaselineRunID)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&w, "- Last green commit: `%s`\n", base.Commit)
	} else {
		w.WriteString("- Last green commit: none; no earlier suite of this feature was clean\n")
	}
	fmt.Fprintf(&w, "- Random-order seed: %d\n", run.Seed)
	if strings.HasPrefix(run.Reason, "the suite could not run") {
		fmt.Fprintf(&w, "\n%s.\n", sentenceText(run.Reason))
	}
	var regressed, flaky []store.ImplementSuiteTest
	for _, t := range tests {
		switch {
		case t.Regression:
			regressed = append(regressed, t)
		case t.Note == suiteFlakyNote:
			flaky = append(flaky, t)
		}
	}
	if len(regressed) > 0 {
		w.WriteString("\nTests that were green and are not any more:\n")
		writeSuiteTests(&w, regressed, func(t store.ImplementSuiteTest) string {
			state := t.Status
			if t.RerunStatus != "" {
				state += ", " + t.RerunStatus + " again on the rerun"
			}
			return state
		})
	}
	if len(flaky) > 0 {
		w.WriteString("\nPossibly flaky (not green on the first run, passed on the rerun of the same commit):\n")
		writeSuiteTests(&w, flaky, func(store.ImplementSuiteTest) string { return "" })
	}
	return w.String(), nil
}

func writeSuiteTests(w *strings.Builder, tests []store.ImplementSuiteTest, state func(store.ImplementSuiteTest) string) {
	for i, t := range tests {
		if i == maxSuiteListed {
			fmt.Fprintf(w, "- and %d more\n", len(tests)-maxSuiteListed)
			return
		}
		line := "- `" + strings.ReplaceAll(clipText(t.TestID, 300), "`", "'") + "`"
		if s := state(t); s != "" {
			line += ": " + s
		}
		w.WriteString(line + "\n")
	}
}

// sentenceText starts text with a capital letter and drops a final full stop.
func sentenceText(text string) string {
	text = strings.TrimSuffix(strings.Join(strings.Fields(text), " "), ".")
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// implementStoryTestsOutput is the result of a story's planned tests.
type implementStoryTestsOutput struct {
	Story    string   `json:"story"`
	TPIDs    []string `json:"tp_ids,omitempty"`
	Selector string   `json:"selector,omitempty"`
	Selected int      `json:"selected"`
	Failing  []string `json:"failing,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// storyTests runs the story's planned tests in its worker's checkout. Returns
//
//	green  every selected test passed
//	red    a selected test failed or errored, or the tests could not run; the
//	       reason is the attempt's failure, so the next attempt receives it
//	none   the story has no planned tests, or no test in the checkout carries
//	       one of its test-plan ids yet
func (s *implementSuite) storyTests(ctx context.Context, opts Options, _ ActivityRequest) (ActivityResult, error) {
	if s.rt == nil || s.rt.worker == nil {
		return ActivityResult{}, errors.New("the step belongs to a story worker run")
	}
	row, err := s.rt.workerRow(ctx, opts)
	if err != nil {
		return ActivityResult{}, err
	}
	revision, err := implementStoryRevision(ctx, opts.DB, row)
	if err != nil {
		return ActivityResult{}, err
	}
	return s.runStoryTests(ctx, opts, row, revision.Body)
}

// runStoryTests runs the planned tests the approved story body names.
func (s *implementSuite) runStoryTests(ctx context.Context, opts Options, row store.ImplementStory, body string) (ActivityResult, error) {
	ids := testscope.StoryTPIDs(body)
	out := implementStoryTestsOutput{Story: row.Key, TPIDs: ids, Selector: testscope.TPSelector(ids)}
	if out.Selector == "" {
		out.Reason = "the story has no planned tests"
		return implementResult("none", out)
	}
	open := s.worktree
	if open == nil {
		open = s.rt.worktree
	}
	if open == nil {
		return ActivityResult{}, errors.New("the run has no worktree")
	}
	worktree, err := open()
	if err != nil {
		return ActivityResult{}, err
	}
	// A repository keeps its old rules until it adopts named states.
	if adopted, err := testenv.Adopted(worktree.Path()); err != nil || !adopted {
		out.Reason = "the repository has not adopted named test states"
		return implementResult("none", out)
	}
	head, err := worktree.RevParse(ctx, "HEAD", git.RevParseOptions{})
	if err != nil {
		return ActivityResult{}, fmt.Errorf("read the story head: %w", err)
	}
	recipe, recipeErr := worktree.ReadBugCheckRecipe(ctx, head)
	attempt, err := s.runFullPhase(ctx, opts, worktree.Path(), recipe, recipeErr, func(junit string) []string {
		return []string{suiteEnvJUnit + "=" + junit, suiteEnvSelect + "=" + out.Selector}
	})
	if err != nil {
		return ActivityResult{}, err
	}
	red := func(reason string) (ActivityResult, error) {
		out.Reason = reason
		if _, err := opts.DB.RecordImplementFailure(ctx, row.Parent, row.Generation, row.Key, clipText(reason, maxImplementReason), s.rt.now()); err != nil {
			return ActivityResult{}, err
		}
		s.rt.refreshStatus(ctx, opts)
		return implementResult("red", out)
	}
	if attempt.cannot != "" {
		return red("The story's planned tests could not run: " + attempt.cannot)
	}
	tokens := make([]string, 0, len(ids))
	for _, id := range ids {
		if t := testscope.TPToken(id); t != "" {
			tokens = append(tokens, t)
		}
	}
	var failing []string
	for _, id := range sortedCaseIDs(attempt.cases) {
		if !carriesToken(id, tokens) {
			continue
		}
		out.Selected++
		c := attempt.cases[id]
		if c.Status == junitxml.Failed || c.Status == junitxml.Error {
			entry := id + " (" + c.Status
			if c.Message != "" {
				entry += ": " + clipText(c.Message, 150)
			}
			failing = append(failing, entry+")")
		}
	}
	if out.Selected == 0 {
		out.Reason = "no test in the checkout carries one of the story's test-plan ids yet"
		return implementResult("none", out)
	}
	if len(failing) > 0 {
		out.Failing = failing
		if len(out.Failing) > maxSuiteListed {
			out.Failing = out.Failing[:maxSuiteListed]
		}
		listed := strings.Join(out.Failing, "; ")
		if more := len(failing) - len(out.Failing); more > 0 {
			listed += fmt.Sprintf("; and %d more", more)
		}
		return red("The story's planned tests are not green: " + listed)
	}
	return implementResult("green", out)
}

func sortedCaseIDs(cases map[string]junitxml.Case) []string {
	ids := make([]string, 0, len(cases))
	for id := range cases {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// carriesToken reports whether a test id names one of the test-plan tokens,
// matched case-insensitively and not as the prefix of a longer number.
func carriesToken(id string, tokens []string) bool {
	lower := strings.ToLower(id)
	for _, token := range tokens {
		for rest := lower; ; {
			i := strings.Index(rest, token)
			if i < 0 {
				break
			}
			end := i + len(token)
			if end == len(rest) || rest[end] < '0' || rest[end] > '9' {
				return true
			}
			rest = rest[end:]
		}
	}
	return false
}
