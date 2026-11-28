package turn

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/brainstorm"
	"github.com/cloudvane/litefactory/internal/codex"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/taskdiscussion"
)

// This regression uses the production openers and production CLI argument
// builder. It checks overlap itself, without assuming permission precedence.
func TestAdvisoryRenderedPolicySeparatesEvidenceFromDeniedRoots(t *testing.T) {
	repo := gittest.New(t)
	repo.WriteFile("evidence.txt", "pinned repository evidence\n")
	commit := repo.Commit("evidence")
	binary, err := git.Resolve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	paths := advisoryTestPaths(t)
	openers := map[string]func() (*judgeWorkspace, error){
		"judge": func() (*judgeWorkspace, error) {
			return (&JudgeService{Paths: paths, Git: binary}).openJudgeWorkspace(t.Context(), store.JudgeRequest{}, judgeContext{Repository: repo.Dir, Commit: commit})
		},
		"task-advisory": func() (*judgeWorkspace, error) {
			return (&TaskAdvisoryRunner{Paths: paths, Git: binary}).openTaskAdvisoryWorkspace(t.Context(), taskdiscussion.RunRequest{Basis: taskdiscussion.Basis{Commit: commit, Evidence: json.RawMessage(`{}`)}, Context: json.RawMessage(`[]`)}, TaskAdvisoryGuidance{RepositoryPath: repo.Dir})
		},
		"brainstorm-scan": func() (*judgeWorkspace, error) {
			w, e := (&BrainstormScanRunner{Paths: paths, Git: binary}).openWorkspace(t.Context(), store.Repo{Path: repo.Dir, BaseBranch: strings.TrimSpace(repo.Git("branch", "--show-current"))}, brainstorm.RunRequest{ContextFiles: map[string][]byte{"input.json": []byte(`{}`)}})
			if e != nil {
				return nil, e
			}
			return w.judgeWorkspace, nil
		},
	}
	for name, open := range openers {
		t.Run(name, func(t *testing.T) {
			w, e := open()
			if e != nil {
				t.Fatal(e)
			}
			defer func() {
				if name == "brainstorm-scan" {
					_ = os.Chmod(filepath.Join(w.context, "brainstorm"), 0700)
				}
				if e := w.close(context.Background()); e != nil {
					t.Error(e)
				}
			}()
			args := advisoryPolicyArguments(t, paths, w)
			var table string
			for _, a := range args {
				if strings.HasPrefix(a, "permissions.factory_judge.filesystem=") {
					table = strings.TrimPrefix(a, "permissions.factory_judge.filesystem=")
				}
			}
			var policy map[string]string
			if e := json.Unmarshal([]byte(strings.ReplaceAll(table, `"="`, `":"`)), &policy); e != nil {
				t.Fatalf("policy %q: %v", table, e)
			}
			for _, required := range []string{w.repo, w.context} {
				if policy[required] != "read" {
					t.Errorf("required evidence root %s lacks read grant", required)
				}
				canonical, e := filepath.EvalSymlinks(required)
				if e != nil {
					t.Fatal(e)
				}
				for denied, access := range policy {
					if access != "deny" {
						continue
					}
					if resolved, e := filepath.EvalSymlinks(denied); e == nil {
						denied = resolved
					}
					relative, e := filepath.Rel(denied, canonical)
					if e == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
						t.Errorf("required evidence root %s overlaps canonical deny root %s", canonical, denied)
					}
				}
			}
		})
	}
}

func advisoryPolicyArguments(t *testing.T, paths config.Paths, w *judgeWorkspace) []string {
	t.Helper()
	dir := t.TempDir()
	capture := filepath.Join(dir, "args.json")
	executable := filepath.Join(dir, "codex")
	testExecutable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	script := "#!/bin/sh\nexec " + quote(testExecutable) + " -test.run='^TestAdvisoryPolicyFixtureProcess$' -- advisory-policy " + quote(capture) + " \"$@\"\n"
	if e = os.WriteFile(executable, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	auth := filepath.Join(dir, "operator", ".codex")
	if e = os.MkdirAll(auth, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(auth, "auth.json"), []byte(`{}`), 0600); e != nil {
		t.Fatal(e)
	}
	runner, e := codex.New(codex.Options{Paths: paths, Codex: config.Codex{Binary: executable, TimeoutSeconds: 20}, Model: "gpt-6-astra", Environ: []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Dir(auth), "CODEX_HOME=" + auth}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if e != nil {
		t.Fatal(e)
	}
	launch, e := agent.NewMCPLaunchSpec("/usr/bin/false", filepath.Join(dir, "descriptor.json"), "policy", agent.JudgeToolNames()...)
	if e != nil {
		t.Fatal(e)
	}
	_, e = runner.RunJudge(t.Context(), agent.JudgeRequest{Invocation: agent.DoctorRequest{Attempt: "policy", Model: "gpt-6-astra", Prompt: "fixture", WorkingDirectory: w.repo, ReadableDirectories: []string{w.context}, MCPLaunch: launch}})
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(capture)
	if e != nil {
		t.Fatal(e)
	}
	var args []string
	if e = json.Unmarshal(raw, &args); e != nil {
		t.Fatal(e)
	}
	return args
}

func TestAdvisoryPolicyFixtureProcess(t *testing.T) {
	var args []string
	for i, a := range os.Args {
		if a == "advisory-policy" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) < 2 {
		return
	}
	switch args[1] {
	case "--version":
		_, _ = io.WriteString(os.Stdout, "codex-cli 0.160.0\n")
	case "debug":
		_, _ = io.WriteString(os.Stdout, `{"models":[]}`+"\n")
	default:
		raw, _ := json.Marshal(args[1:])
		if e := os.WriteFile(args[0], raw, 0600); e != nil {
			os.Exit(2)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		_, _ = io.WriteString(os.Stdout, `{"type":"turn.completed","usage":{"input_tokens":0,"output_tokens":0}}`+"\n")
	}
	os.Exit(0)
}
