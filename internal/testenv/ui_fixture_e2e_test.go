package testenv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/junitxml"
)

// The UI fixture (testdata/ui-fixture) is a small python-fastapi page whose
// Playwright test declares the state "initialized". Its pytest run goes
// through the repository's real named-state conftest hook, which calls the
// litefactory testenv CLI; here that CLI is this test binary in "cli" helper
// mode, forwarding each call to a broker that serves it from a real Service.
const (
	uiFixture       = "ui-fixture"
	uiBrokenFixture = "ui-fixture-broken"
	uiTestName      = "test_page_lists_its_copy_and_passes_design_checks"
	brokerEnv       = "LF_UI_BROKER_URL"
	uiRequiredEnv   = "LF_UI_FIXTURE_REQUIRED"
	uiRunTimeout    = 5 * time.Minute
)

// uiDesignChecks are the design checks of the fixture's Playwright test.
var uiDesignChecks = []string{"horizontal-overflow", "overlapping-control", "accessibility", "console-errors", "screenshot"}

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

// runCLIShim is the litefactory testenv CLI the conftest hook calls: it posts
// its arguments and stdin to the broker and replays the broker's answer.
func runCLIShim(args []string) int {
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cli shim:", err)
		return 2
	}
	body, err := json.Marshal(shimCall{Args: args, Stdin: string(stdin)})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cli shim:", err)
		return 2
	}
	client := &http.Client{Timeout: uiRunTimeout}
	resp, err := client.Post(os.Getenv(brokerEnv), "application/json", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, "cli shim:", err)
		return 2
	}
	defer resp.Body.Close()
	var ans shimAnswer
	if err := json.NewDecoder(resp.Body).Decode(&ans); err != nil {
		fmt.Fprintln(os.Stderr, "cli shim:", err)
		return 2
	}
	_, _ = os.Stdout.WriteString(ans.Stdout)
	_, _ = os.Stderr.WriteString(ans.Stderr)
	return ans.Code
}

type shimCall struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

type shimAnswer struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Code   int    `json:"code"`
}

// broker serves the testenv CLI calls of one fixture checkout from s, the
// way cmd_testenv does, and records what it handed out.
type broker struct {
	s       *Service
	repoDir string

	mu       sync.Mutex
	handed   []*Descriptor
	released map[string]bool
}

func startBroker(t *testing.T, s *Service, repoDir string) (*broker, string) {
	t.Helper()
	b := &broker{s: s, repoDir: repoDir, released: map[string]bool{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: b, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return b, "http://" + ln.Addr().String() + "/"
}

func (b *broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var call shimCall
	ans := shimAnswer{}
	if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
		ans = shimAnswer{Stderr: err.Error(), Code: 2}
	} else if out, err := b.serve(r.Context(), call); err != nil {
		ans = shimAnswer{Stderr: err.Error(), Code: 1}
	} else {
		ans.Stdout = out
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ans)
}

func (b *broker) serve(ctx context.Context, call shimCall) (string, error) {
	if len(call.Args) < 2 || call.Args[0] != "testenv" {
		return "", fmt.Errorf("unexpected call %q", call.Args)
	}
	fs := flag.NewFlagSet(call.Args[1], flag.ContinueOnError)
	repoDir := fs.String("repo-dir", ".", "")
	state := fs.String("state", "", "")
	asEnv := fs.Bool("env", false, "")
	id := fs.String("id", "", "")
	dirty := fs.Bool("dirty", false, "")
	if err := fs.Parse(call.Args[2:]); err != nil {
		return "", err
	}
	same, err := sameDir(*repoDir, b.repoDir)
	if err != nil {
		return "", fmt.Errorf("--repo-dir %s: %w", *repoDir, err)
	}
	if !same {
		return "", fmt.Errorf("--repo-dir %s is not the fixture checkout %s", *repoDir, b.repoDir)
	}
	switch call.Args[1] {
	case "collect":
		var in struct {
			Tests []CollectedTest `json:"tests"`
		}
		if err := json.Unmarshal([]byte(call.Stdin), &in); err != nil {
			return "", err
		}
		f, err := LoadStateFileIfPresent(b.repoDir)
		if err != nil {
			return "", err
		}
		res, err := Collect(f, in.Tests)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(res)
		return string(raw), err
	case "request":
		if !*asEnv {
			return "", errors.New("the conftest hook asks for --env")
		}
		d, err := b.s.Request(ctx, *state, RequestOptions{})
		if err != nil {
			return "", err
		}
		b.mu.Lock()
		b.handed = append(b.handed, d)
		b.mu.Unlock()
		return strings.Join(d.Env(), "\n") + "\n", nil
	case "release":
		if err := b.s.Release(ctx, *id, *dirty); err != nil {
			return "", err
		}
		b.mu.Lock()
		b.released[*id] = *dirty
		b.mu.Unlock()
		return "", nil
	}
	return "", fmt.Errorf("unknown testenv command %q", call.Args[1])
}

func sameDir(a, b string) (bool, error) {
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false, err
	}
	rb, err := filepath.EvalSymlinks(b)
	if err != nil {
		return false, err
	}
	return ra == rb, nil
}

// uiRun is one pytest process of the fixture suite.
type uiRun struct {
	err    error
	output string
	cases  []junitxml.Case
}

// runUISuite runs the full-phase command of the fixture's check recipe in
// repoDir, as the factory suite does: with a JUnit report at LF_JUNIT_XML and
// a random-order seed, and with no database or app address of its own, so
// both can only come from the environment service through the conftest hook.
func runUISuite(t *testing.T, repoDir, brokerURL string, extra ...string) uiRun {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoDir, ".litefactory", "bug-checks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := config.ParseBugCheckRecipe(raw)
	if err != nil {
		t.Fatalf("the fixture's check recipe: %v", err)
	}
	if len(recipe.Phases.Full.Commands) != 1 {
		t.Fatalf("the fixture's recipe has %d full-phase commands, want 1", len(recipe.Phases.Full.Commands))
	}
	command := recipe.Phases.Full.Commands[0]
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	cli := filepath.Join(tmp, "litefactory")
	script := "#!/bin/sh\n" + helperEnv + "=cli exec \"" + bin + "\" \"$@\"\n"
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	junit := filepath.Join(tmp, "junit.xml")

	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "TEST_DATABASE_URL" || name == "TEST_BASE_URL" || strings.HasPrefix(name, "LF_TESTENV_") && name != fixtureBinEnv {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "LF_JUNIT_XML="+junit, "LF_TEST_SEED=7", "LF_TESTENV_CLI="+cli, brokerEnv+"="+brokerURL, "PYTHONDONTWRITEBYTECODE=1")
	env = append(env, extra...)

	ctx, cancel := context.WithTimeout(context.Background(), uiRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command.Argv[0], command.Argv[1:]...)
	cmd.Dir = filepath.Join(repoDir, filepath.FromSlash(command.CWD))
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, runErr := cmd.CombinedOutput()
	run := uiRun{err: runErr, output: string(out)}
	if f, err := os.Open(junit); err == nil {
		run.cases, err = junitxml.Parse(f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("parse the JUnit report: %v\n%s", err, out)
		}
	}
	return run
}

// uiCase returns the fixture's Playwright test case of a run.
func (r uiRun) uiCase(t *testing.T) junitxml.Case {
	t.Helper()
	for _, c := range r.cases {
		if strings.Contains(c.ID, uiTestName) {
			return c
		}
	}
	t.Fatalf("the run reported no %s (error %v):\n%s", uiTestName, r.err, r.output)
	return junitxml.Case{}
}

// TestTP021PlaywrightGetsItsOwnCopyAndAppFromTheService covers AC-001: run
// through the fixture's check recipe, two parallel pytest processes each get
// their own copy and app address from the service, see exactly the seeded
// records at 1280 and 390 px, and do not see each other's form entries.
func TestTP021PlaywrightGetsItsOwnCopyAndAppFromTheService(t *testing.T) {
	requireUIToolchain(t)
	forEachBackend(t, false, func(t *testing.T, e *env) {
		e.repoDir = copyFixture(t, uiFixture)
		s := e.service(nil)
		b, url := startBroker(t, s, e.repoDir)

		peers := []string{"entry-one", "entry-two"}
		barrier := t.TempDir()
		runs := make([]uiRun, len(peers))
		var wg sync.WaitGroup
		for i, entry := range peers {
			wg.Go(func() {
				runs[i] = runUISuite(t, e.repoDir, url,
					"UI_FIXTURE_ENTRY="+entry, "UI_FIXTURE_BARRIER_DIR="+barrier, "UI_FIXTURE_PEERS="+strings.Join(peers, ","))
			})
		}
		wg.Wait()

		for i, r := range runs {
			c := r.uiCase(t)
			if r.err != nil || c.Status != junitxml.Passed {
				t.Errorf("process %s: %s %q (exit %v):\n%s", peers[i], c.Status, c.Message, r.err, r.output)
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.handed) != len(peers) {
			t.Fatalf("the service handed out %d copies, want one per process (%d)", len(b.handed), len(peers))
		}
		ids, dsns, apps := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, d := range b.handed {
			if d.State != "initialized" || d.AppURL == "" || d.DSN == "" {
				t.Errorf("descriptor %+v: want state initialized with a copy and an app address", d)
			}
			ids[d.ID], dsns[d.DSN], apps[d.AppURL] = true, true, true
			if dirty, ok := b.released[d.ID]; !ok || !dirty {
				t.Errorf("copy %s was not released as dirty at session end", d.ID)
			}
		}
		if len(ids) != len(peers) || len(dsns) != len(peers) || len(apps) != len(peers) {
			t.Errorf("the processes shared a copy or an app: ids %v, dsns %v, apps %v", ids, dsns, apps)
		}
		for _, c := range e.copies(t) {
			if c.Status == CopyLeased {
				t.Errorf("copy %s is still leased after the run", c.ID)
			}
		}
	})
}

// TestTP022EachBrokenPageFailsItsDesignCheck covers AC-002: the intact page
// passes, and each broken variant fails with a message naming exactly its
// design check.
func TestTP022EachBrokenPageFailsItsDesignCheck(t *testing.T) {
	requireUIToolchain(t)
	cases := []struct{ variant, check string }{
		{"", ""},
		{"overflow", "horizontal-overflow"},
		{"overlap", "overlapping-control"},
		{"missing-label", "accessibility"},
		{"console-error", "console-errors"},
		{"layout-change", "screenshot"},
	}
	for _, tc := range cases {
		name := tc.variant
		if name == "" {
			name = "intact"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "fake")
			e.repoDir = copyFixture(t, uiFixture)
			if tc.variant != "" {
				page, err := os.ReadFile(filepath.Join("testdata", uiBrokenFixture, tc.variant, "app", "page.html"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(e.repoDir, "app", "page.html"), page, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, url := startBroker(t, e.service(nil), e.repoDir)
			r := runUISuite(t, e.repoDir, url)
			c := r.uiCase(t)
			if tc.check == "" {
				if r.err != nil || c.Status != junitxml.Passed {
					t.Fatalf("the intact page: %s %q (exit %v):\n%s", c.Status, c.Message, r.err, r.output)
				}
				return
			}
			if r.err == nil || c.Status != junitxml.Failed {
				t.Fatalf("variant %s: %s (exit %v), want a failure:\n%s", tc.variant, c.Status, r.err, r.output)
			}
			if !strings.Contains(c.Message, tc.check) {
				t.Errorf("variant %s fails without naming %s: %q", tc.variant, tc.check, c.Message)
			}
			for _, other := range uiDesignChecks {
				if other != tc.check && strings.Contains(c.Message, other) {
					t.Errorf("variant %s also fails %s: %q", tc.variant, other, c.Message)
				}
			}
			if slices.ContainsFunc([]string{"seeded-records", "form-isolation"}, func(s string) bool { return strings.Contains(c.Message, s) }) {
				t.Errorf("variant %s breaks the page's data, not only its design: %q", tc.variant, c.Message)
			}
		})
	}
}
