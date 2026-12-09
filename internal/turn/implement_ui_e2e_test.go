package turn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/bugchecks"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/testenv"
)

// The UI fixture of the test environment service: a FastAPI notes app with
// one Playwright test running five design checks, and its broken variants.
const (
	uiFixtureDir      = "../testenv/testdata/ui-fixture"
	uiFixtureOverflow = "../testenv/testdata/ui-fixture-broken/overflow/app/page.html"
	uiFixtureTest     = "test_page_lists_its_copy_and_passes_design_checks"
)

// uiRequiredEnv turns a missing UI toolchain from a skip into a failure.
const uiRequiredEnv = "LF_UI_FIXTURE_REQUIRED"

var (
	uiToolchainOnce    sync.Once
	uiToolchainDir     string
	uiToolchainMissing string
)

// uiPythonModules are the modules the UI fixture's app and Playwright test import.
const uiPythonModules = "import fastapi, uvicorn, pytest, playwright"

// uiPythonCandidates lists the python3 interpreters to try, in order: the one
// LF_UI_FIXTURE_PYTHON names, every python3 on PATH, then the usual install
// places. A factory host may put a system python3 without the packages first.
func uiPythonCandidates() []string {
	var out []string
	if p := os.Getenv("LF_UI_FIXTURE_PYTHON"); p != "" {
		out = append(out, p)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir != "" {
			out = append(out, filepath.Join(dir, "python3"))
		}
	}
	return append(out, "/usr/local/bin/python3", "/opt/homebrew/bin/python3")
}

// requireUIToolchain finds a python3 with fastapi, uvicorn, pytest and
// playwright and puts its directory first on PATH, so the fixture's
// commands, which call python3, use it. Without one the test skips, unless
// LF_UI_FIXTURE_REQUIRED=1 asks the run to fail instead. It changes PATH, so
// a test calling it must not be parallel.
func requireUIToolchain(t *testing.T) {
	t.Helper()
	uiToolchainOnce.Do(func() {
		var tried []string
		seen := map[string]bool{}
		for _, py := range uiPythonCandidates() {
			if seen[py] {
				continue
			}
			seen[py] = true
			if info, err := os.Stat(py); err != nil || info.IsDir() {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			out, err := exec.CommandContext(ctx, py, "-c", uiPythonModules).CombinedOutput()
			cancel()
			if err == nil {
				uiToolchainDir = filepath.Dir(py)
				return
			}
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			tried = append(tried, py+": "+lines[len(lines)-1])
		}
		uiToolchainMissing = "a python3 with fastapi, uvicorn, pytest and playwright; tried " + strings.Join(tried, "; ")
		if len(tried) == 0 {
			uiToolchainMissing = "a python3 with fastapi, uvicorn, pytest and playwright; none found on PATH"
		}
	})
	if uiToolchainMissing != "" {
		if os.Getenv(uiRequiredEnv) == "1" {
			t.Fatalf("the UI fixture needs %s", uiToolchainMissing)
		}
		t.Skipf("the UI fixture needs %s; set %s=1 to fail instead", uiToolchainMissing, uiRequiredEnv)
	}
	t.Setenv("PATH", uiToolchainDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// uiFixtureFiles reads every file of the UI fixture by slash path, the
// screenshot baselines byte for byte.
func uiFixtureFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	mustProgress(t, filepath.WalkDir(uiFixtureDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && (d.Name() == "__pycache__" || d.Name() == ".pytest_cache") {
				return filepath.SkipDir
			}
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(uiFixtureDir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(raw)
		return nil
	}))
	if _, ok := files["app/page.html"]; !ok {
		t.Fatalf("the UI fixture at %s has no app/page.html", uiFixtureDir)
	}
	return files
}

// uiFixtureRunner is a real runner for the suite on the UI fixture. Each call
// seeds a fresh directory database with the state file's seed, starts the
// checkout's own app with the state file's app start command, waits for its
// ready path and runs the recipe command (pytest with Playwright) against it.
//
// In production the database copy and the app come from the test environment
// service (TP-021 covers that path). TP-X04 is about the merge, the red suite,
// the stopped gate and the triage routing, so the runner starts the app
// directly instead.
type uiFixtureRunner struct {
	t       *testing.T
	mu      sync.Mutex
	reports []string // JUnit reports of every call, in order
	outputs []string // combined output of every call, in order
}

func (r *uiFixtureRunner) blocked(format string, args ...any) bugchecks.CommandResult {
	reason := fmt.Sprintf(format, args...)
	r.t.Logf("ui-fixture runner: %s", reason)
	return bugchecks.CommandResult{Outcome: "blocked", Reason: reason}
}

func (r *uiFixtureRunner) run(ctx context.Context, worktree string, command config.BugCheckCommand, env, _ []string) bugchecks.CommandResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	file, err := testenv.LoadStateFile(worktree)
	if err != nil {
		return r.blocked("state file: %v", err)
	}
	state, ok := file.States["initialized"]
	if !ok || state.App == nil {
		return r.blocked("the state file declares no initialized state with an app")
	}
	db := filepath.Join(r.t.TempDir(), "db")
	base := append(os.Environ(), "TEST_DATABASE_URL="+db, "PYTHONDONTWRITEBYTECODE=1")

	seedCtx, cancelSeed := context.WithTimeout(ctx, 60*time.Second)
	seed := exec.CommandContext(seedCtx, "sh", "-c", state.Seed)
	seed.Dir, seed.Env = worktree, base
	out, err := seed.CombinedOutput()
	cancelSeed()
	if err != nil {
		return r.blocked("seed %q: %v: %s", state.Seed, err, out)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return r.blocked("free port: %v", err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	_ = l.Close()
	if !ok {
		return r.blocked("free port: unexpected address %s", l.Addr())
	}
	port := addr.Port

	var appLog bytes.Buffer
	app := exec.Command("sh", "-c", state.App.Start)
	app.Dir = worktree
	app.Env = append(append([]string{}, base...), fmt.Sprintf("PORT=%d", port))
	app.Stdout, app.Stderr = &appLog, &appLog
	app.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := app.Start(); err != nil {
		return r.blocked("start app: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = app.Wait(); close(exited) }()
	defer func() {
		_ = syscall.Kill(-app.Process.Pid, syscall.SIGKILL)
		<-exited
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	ready := state.App.ReadyPath
	if ready == "" {
		ready = "/"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(baseURL + ready)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				break
			}
		}
		select {
		case <-exited:
			return r.blocked("the app exited before it was ready: %s", appLog.String())
		case <-ctx.Done():
			return r.blocked("%v", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return r.blocked("the app did not answer %s within 60s: %s", ready, appLog.String())
		}
	}

	timeout := time.Duration(command.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	runCtx, cancelRun := context.WithTimeout(ctx, timeout)
	defer cancelRun()
	var output bytes.Buffer
	cmd := exec.CommandContext(runCtx, command.Argv[0], command.Argv[1:]...)
	cmd.Dir = filepath.Join(worktree, filepath.FromSlash(command.CWD))
	cmd.Env = append(append(append([]string{}, base...), env...),
		"TEST_BASE_URL="+baseURL,
		// An absent CLI keeps the fixture's named-state hook inert, so the
		// test uses the database and app given here.
		"LF_TESTENV_CLI=lf-testenv-cli-absent")
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	r.outputs = append(r.outputs, output.String())
	for _, pair := range env {
		if junit, ok := strings.CutPrefix(pair, suiteEnvJUnit+"="); ok {
			raw, _ := os.ReadFile(junit)
			r.reports = append(r.reports, string(raw))
		}
	}
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || runCtx.Err() != nil {
			return r.blocked("run %v: %v: %s", command.Argv, err, clipText(output.String(), 2000))
		}
		code = exit.ExitCode()
	}
	if code == 0 {
		return bugchecks.CommandResult{Outcome: "passed", Exit: &code, CleanupConfirmed: true, CaptureComplete: true}
	}
	return bugchecks.CommandResult{Outcome: "failed", Exit: &code, CleanupConfirmed: true, CaptureComplete: true}
}

// newUIFixtureFlow is the triage flow of TP-016 on the UI fixture: main and
// the feature branch start from the intact UI fixture and the suite runs the
// fixture's real Playwright test through uiFixtureRunner.
func newUIFixtureFlow(t *testing.T) (*triageFlow, *uiFixtureRunner) {
	t.Helper()
	ctx := t.Context()
	g := newImplementGit(t, implementStories(2, nil)...)
	for rel, content := range uiFixtureFiles(t) {
		g.repo.WriteFile(rel, content)
	}
	g.repo.Commit("ui fixture: FastAPI notes app with a Playwright test")
	g.repo.Git("push", "--quiet", "origin", gittest.DefaultBranch)
	g.repo.Git("branch", "--force", implementFeature, gittest.DefaultBranch)
	g.repo.Git("push", "--quiet", "--force", "origin", implementFeature)
	g.repo.Git("fetch", "--quiet", "origin")

	runner := &uiFixtureRunner{t: t}
	fl := &testFirstFlow{implementGit: g, t: t, env: &fakeTestEnv{}, bodies: map[string]string{}}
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
	fl.suite = &implementSuite{rt: &implementRuntime{}, bindings: &b, run: runner.run, seed: func() int64 { return 7 }}
	fl.ready()
	return &triageFlow{testFirstFlow: fl}, runner
}

// TP-X04 (cross-story 003+004+005, state ui-fixture): a story merge that
// brings in the overflow variant of the page turns the green Playwright test
// red after the merge, the merge gate stops, and triage sends the failure to
// the story worker as product wrong (story-005 AC-002).
func TestTPX04MergedOverflowVariantIsCaughtAndTriagedAsProductWrong(t *testing.T) {
	requireUIToolchain(t)
	tf, runner := newUIFixtureFlow(t)

	// story-001 merges a harmless change: the suite stays clean and the
	// Playwright test is green on the merged head.
	tf.pushStory("story-001", "README.md", "# UI fixture\n\nstory-001 touched only the README.\n")
	first := tf.mergeStory("story-001")
	if first.State != "clean" {
		t.Fatalf("after story-001's harmless merge the suite is clean: %+v\nlast run output:\n%s", first, runner.lastOutput())
	}
	var playwright string
	for _, tc := range tf.suiteTests(first.RunID) {
		if strings.Contains(tc.TestID, uiFixtureTest) {
			playwright = tc.TestID
			if !tc.Green() {
				t.Fatalf("the Playwright test is green after story-001's merge: %+v", tc)
			}
		}
	}
	if playwright == "" {
		t.Fatalf("the suite after story-001's merge ran no %s: %+v", uiFixtureTest, tf.suiteTests(first.RunID))
	}

	// story-002 merges the overflow variant of the page.
	overflow, err := os.ReadFile(uiFixtureOverflow)
	mustProgress(t, err)
	tf.pushStory("story-002", "app/page.html", string(overflow))
	reportsBefore := len(runner.reports)
	out := tf.mergeStory("story-002")
	if out.State != "regression" || len(out.Regressions) != 1 || out.Regressions[0] != playwright || out.Story != "story-002" {
		t.Fatalf("after story-002's merge the Playwright test is a regression of story-002: %+v\nlast run output:\n%s", out, runner.lastOutput())
	}
	var regressed bool
	for _, tc := range tf.suiteTests(out.RunID) {
		if tc.TestID == playwright {
			regressed = tc.Regression && !tc.Green()
		}
	}
	if !regressed {
		t.Fatalf("the suite run records %s as a confirmed regression: %+v", playwright, tf.suiteTests(out.RunID))
	}
	// The suite keeps no failure message per test, so the design check that
	// failed is read from the JUnit reports the suite's runs wrote.
	after := strings.Join(runner.reports[reportsBefore:], "\n")
	if !strings.Contains(after, uiFixtureTest) || !strings.Contains(after, "horizontal-overflow") || !strings.Contains(after, "390px") {
		t.Fatalf("the failure after story-002's merge names horizontal-overflow at 390px:\n%s", after)
	}
	_, failure, _ := strings.Cut(after, "horizontal-overflow")
	t.Logf("%d Playwright suite runs; failure after story-002: horizontal-overflow%s", len(runner.reports), clipText(failure, 160))
	tf.test = playwright

	// The merge gate stops on the regression.
	if gate := tf.gate(); gate != "stopped" {
		t.Fatalf("the merge gate stops on the regression: %s", gate)
	}

	// The graph routes the regression to triage, whose verdict is product
	// wrong and goes to the story worker.
	tf.graph = newTriageGraph(t, tf.db, tf.coord.definition.Profile, tf.coord.req.SessionID, "suite_after_merge")
	if next := tf.graph.complete(tf.graph.start("suite_after_merge"), "regression", out); next != "triage" {
		t.Fatalf("suite_after_merge=regression routes to %s", next)
	}
	tf.syncCheckout()
	verdict := agentresult.ImplementTriage{Verdict: agentresult.TriageProductWrong, Tests: []string{playwright},
		Reasoning: "story-002's page adds a 600 px wide strip, so the page scrolls sideways on a phone.",
		Behaviour: "the page must not overflow horizontally at 390 px", Criterion: "story-005 AC-002", Location: "app/page.html", Story: "story-002"}
	outcome, routed, note := tf.triage(verdict, nil)
	for _, want := range []string{`"triage"`, playwright, out.Commit, out.LastGreen, "story-002"} {
		if !strings.Contains(note, want) {
			t.Errorf("the triage hand-off does not carry %q:\n%s", want, note)
		}
	}
	if outcome != "product_wrong" || routed.Verdict == nil || routed.Origin == nil || routed.Origin.RunID != out.RunID {
		t.Fatalf("triage_route = %s %+v (unusable %q)", outcome, routed, routed.Unusable)
	}
	if tf.graph.current != "product_fix" {
		t.Fatalf("triage_route=product_wrong routes to %s, want product_fix", tf.graph.current)
	}
	_, handoff := tf.fixHandoff("product_fix")
	for _, want := range []string{`"triage_verdict"`, playwright, "the page must not overflow horizontally at 390 px", "story-005 AC-002", "app/page.html"} {
		if !strings.Contains(handoff, want) {
			t.Errorf("the product_fix hand-off misses %q:\n%s", want, handoff)
		}
	}
}

func (r *uiFixtureRunner) lastOutput() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.outputs) == 0 {
		return "(no run)"
	}
	return clipText(r.outputs[len(r.outputs)-1], 4000)
}
