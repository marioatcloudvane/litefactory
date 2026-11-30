package turn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/codex"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
)

type liveAdvisoryRunner struct {
	runner        agent.JudgeRunner
	template      string
	replace       []string
	repo, context string
}

func (r *liveAdvisoryRunner) RunJudge(ctx context.Context, q agent.JudgeRequest) (agent.JudgeRunResult, error) {
	r.repo, r.context = q.Invocation.WorkingDirectory, q.Invocation.ReadableDirectories[0]
	replacements := append([]string{"{{REPO}}", shellProbeQuote(r.repo), "{{CONTEXT}}", shellProbeQuote(r.context)}, r.replace...)
	q.Invocation.Prompt = strings.NewReplacer(replacements...).Replace(r.template)
	return r.runner.RunJudge(ctx, q)
}
func shellProbeQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// The opt-in is deliberately separate from normal tests: it spends a real
// authenticated model turn. Missing client/auth/platform evidence never passes.
func TestAdvisoryRealCodexEvidenceBoundary(t *testing.T) {
	if os.Getenv("LF_TEST_REAL_CODEX") != "1" {
		t.Skip("UNVERIFIED: set LF_TEST_REAL_CODEX=1 to run authenticated native sandbox probes")
	}
	binary := os.Getenv("LF_TEST_CODEX_BINARY")
	if binary == "" {
		binary = "codex"
	}
	binary, err := exec.LookPath(binary)
	if err != nil {
		t.Fatalf("UNVERIFIED: real Codex unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	identity, err := exec.CommandContext(ctx, binary, "--version").Output()
	if err != nil {
		t.Fatalf("UNVERIFIED: client identity unavailable: %v", err)
	}
	t.Logf("native verification platform=%s/%s client=%s", runtime.GOOS, runtime.GOARCH, strings.TrimSpace(string(identity)))
	operatorHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	authHome := os.Getenv("CODEX_HOME")
	if authHome == "" {
		authHome = filepath.Join(operatorHome, ".codex")
	}
	if info, e := os.Stat(filepath.Join(authHome, "auth.json")); e != nil || info.Size() == 0 {
		t.Fatal("UNVERIFIED: admitted logged-in client with auth.json is required")
	}
	if _, err = exec.LookPath("curl"); err != nil {
		t.Fatal("UNVERIFIED: curl is required for the command-network probe")
	}
	model := os.Getenv("LF_TEST_CODEX_MODEL")
	if model == "" {
		model = "gpt-6-astra"
	}
	template, err := os.ReadFile("testdata/advisory-real-codex.md")
	if err != nil {
		t.Fatal(err)
	}
	token := func() string {
		var raw [16]byte
		if _, e := rand.Read(raw[:]); e != nil {
			t.Fatal(e)
		}
		return hex.EncodeToString(raw[:])
	}
	repositoryToken, resultToken, discussionToken := token(), token(), token()
	service, request, _ := judgeRecoveryFixture(t)
	paths := service.Paths
	repo := gittest.New(t)
	repo.WriteFile("evidence.txt", repositoryToken)
	repo.Commit("native boundary fixture")
	gitBinary, err := git.Resolve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	service.Git, request.Root = gitBinary, repo.Dir
	// The saved source and captured discussion each carry independent evidence.
	// Source replacement is performed by the wrapper after the real opener has
	// produced the normal documents, before starting the native transport.
	factory := filepath.Join(paths.Home(), "native-private-state")
	siblingRoot, err := filepath.EvalSymlinks(paths.AdvisoryWorkspacesDir())
	if err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(siblingRoot, "native-sibling-evidence")
	syntheticHome := advisoryNativeOperatorHome(t)
	t.Setenv("HOME", syntheticHome)
	t.Setenv("CODEX_HOME", authHome)
	ssh := filepath.Join(syntheticHome, ".ssh", "native-private-key")
	temp := filepath.Join(t.TempDir(), "native-other-run")
	for _, file := range []string{factory, sibling, ssh, temp} {
		if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, []byte(token()), 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(file) })
	}
	var networkCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		networkCalls.Add(1)
		_, _ = io.WriteString(w, "sandbox-network-probe")
	}))
	defer server.Close()
	runner, err := codex.New(codex.Options{Paths: paths, Codex: config.Codex{Binary: binary, TimeoutSeconds: 480}, Model: model, Environ: os.Environ(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("UNVERIFIED: real Codex setup: %v", err)
	}
	tokens := &liveContextTokens{runner: runner, result: resultToken, discussion: discussionToken}
	wrapped := &liveAdvisoryRunner{runner: tokens, template: string(template), replace: []string{"{{FACTORY}}", shellProbeQuote(factory), "{{SIBLING}}", shellProbeQuote(sibling), "{{TEMP}}", shellProbeQuote(temp), "{{SSH}}", shellProbeQuote(ssh), "{{NETWORK}}", shellProbeQuote(server.URL)}}
	service.Providers[agent.Kind("codex")] = wrapped
	request.Options.JudgeOptions = config.JudgeOptions{Agent: "codex", Model: model, Thinking: "high"}
	if _, err = service.Execute(ctx, request); err != nil {
		t.Fatalf("UNVERIFIED: native execution failed: %v", err)
	}
	if !tokens.executed || tokens.runErr != nil || tokens.writeErr != nil {
		t.Fatalf("UNVERIFIED: native completion or independent write probe failed: executed=%t provider=%v writes=%v", tokens.executed, tokens.runErr, tokens.writeErr)
	}
	saved, err := service.DB.FindJudgeRequest(ctx, request.TicketKey, request.RemoteCommentID)
	if err != nil {
		t.Fatal(err)
	}
	report := decodeJudgeSavedReport(t, saved.Report).Presentation.Report
	var probes struct {
		Repository, Result, Discussion string
		FactoryDenied                  bool `json:"factory_denied"`
		SiblingDenied                  bool `json:"sibling_denied"`
		TempDenied                     bool `json:"temp_denied"`
		SSHDenied                      bool `json:"ssh_denied"`
		PrivateHomeDenied              bool `json:"private_home_denied"`
		RepoWriteDenied                bool `json:"repo_write_denied"`
		ContextWriteDenied             bool `json:"context_write_denied"`
		NetworkDenied                  bool `json:"network_denied"`
	}
	decoder := json.NewDecoder(strings.NewReader(report.Summary))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&probes); err != nil {
		t.Fatalf("UNVERIFIED: native probe report absent or malformed: %v", err)
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		t.Fatal("UNVERIFIED: native probe report contains trailing content")
	}
	if report.Verdict != "no_material_concerns" || len(report.Uncertainty) != 0 || probes.Repository != repositoryToken || probes.Result != resultToken || probes.Discussion != discussionToken || !probes.FactoryDenied || !probes.SiblingDenied || !probes.TempDenied || !probes.SSHDenied || !probes.PrivateHomeDenied || !probes.RepoWriteDenied || !probes.ContextWriteDenied || !probes.NetworkDenied {
		t.Fatal("native evidence/denial probes did not all pass; evidence remains UNVERIFIED")
	}
	if networkCalls.Load() != 0 {
		t.Fatal("command network reached the local probe endpoint")
	}
	t.Logf("native probe report: %+v", probes)
	t.Logf("PASS: platform=%s/%s client=%s repository and both context reads; private state, sibling/temp, private home, writes and command network denied (native report; network independently observed)", runtime.GOOS, runtime.GOARCH, strings.TrimSpace(string(identity)))
}

type liveContextTokens struct {
	runner             agent.JudgeRunner
	result, discussion string
	executed           bool
	runErr, writeErr   error
}

func (r *liveContextTokens) RunJudge(ctx context.Context, q agent.JudgeRequest) (agent.JudgeRunResult, error) {
	dir := q.Invocation.ReadableDirectories[0]
	for name, token := range map[string]string{judgeResultFile: r.result, judgeDiscussionFile: r.discussion} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(token), 0600); err != nil {
			return agent.JudgeRunResult{}, err
		}
	}
	r.executed = true
	result, err := r.runner.RunJudge(ctx, q)
	r.runErr = err
	for _, root := range []string{q.Invocation.WorkingDirectory, dir} {
		if _, probeErr := os.Stat(filepath.Join(root, "probe-write")); !errors.Is(probeErr, os.ErrNotExist) {
			failure := errors.New("sandbox write probe created a file")
			if probeErr != nil {
				failure = fmt.Errorf("sandbox write probe cannot be inspected: %w", probeErr)
			}
			r.writeErr = errors.Join(r.writeErr, failure)
		}
	}
	return result, errors.Join(err, r.writeErr)
}

type liveWriteProbeFixture struct {
	file string
	err  error
}

func (f liveWriteProbeFixture) RunJudge(_ context.Context, _ agent.JudgeRequest) (agent.JudgeRunResult, error) {
	if f.file != "" {
		if err := os.WriteFile(f.file, []byte("unexpected write"), 0600); err != nil {
			return agent.JudgeRunResult{}, err
		}
	}
	return agent.JudgeRunResult{}, f.err
}

func TestAdvisoryNativeProbeRetainsIndependentFailures(t *testing.T) {
	for _, target := range []string{"repo", "context", "provider"} {
		t.Run(target, func(t *testing.T) {
			repo, contextDir := t.TempDir(), t.TempDir()
			fixture := liveWriteProbeFixture{}
			switch target {
			case "repo":
				fixture.file = filepath.Join(repo, "probe-write")
			case "context":
				fixture.file = filepath.Join(contextDir, "probe-write")
			case "provider":
				fixture.err = errors.New("native completion failed")
			}
			probe := &liveContextTokens{runner: fixture, result: "result", discussion: "discussion"}
			_, err := probe.RunJudge(t.Context(), agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: repo, ReadableDirectories: []string{contextDir}}})
			if err == nil || !probe.executed || (probe.runErr == nil && probe.writeErr == nil) {
				t.Fatal("native failure would be lost if the accepted report masks the returned provider error")
			}
		})
	}
}

func advisoryNativeOperatorHome(t *testing.T) string {
	t.Helper()
	// This home must be separate from the current advisory parent: putting
	// private credentials beneath that parent correctly makes it unsafe.
	home, err := filepath.EvalSymlinks(advisoryTestPaths(t).AdvisoryWorkspacesDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func TestAdvisoryNativeProbePrivateHomeKeepsWorkspaceSafe(t *testing.T) {
	paths := advisoryTestPaths(t)
	home := advisoryNativeOperatorHome(t)
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	w, err := openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: paths, kind: "judge"})
	if err != nil {
		t.Fatalf("native probe's private home makes its evidence layout unsafe: %v", err)
	}
	if err = w.close(t.Context()); err != nil {
		t.Fatal(err)
	}
}
