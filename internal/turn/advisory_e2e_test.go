package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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

// TestAdvisoryEvidenceMainPath exercises the native launch boundary for all
// three real workspace openers, then the durable result and replay contracts.
func TestAdvisoryEvidenceMainPath(t *testing.T) {
	t.Run("native launches", func(t *testing.T) {
		paths := advisoryTestPaths(t)
		repo := gittest.New(t)
		repo.WriteFile("evidence.txt", "pinned-evidence\n")
		commit := repo.Commit("advisory evidence")
		repo.Git("update-ref", "refs/remotes/origin/"+repo.Branch(), commit)
		repo.WriteFile("evidence.txt", "later dirty bytes\n")
		binary, err := git.Resolve(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		service := &JudgeService{Paths: paths, Git: binary}
		taskRunner := &TaskAdvisoryRunner{Paths: paths, Git: binary}
		scanRunner := &BrainstormScanRunner{Paths: paths, Git: binary}
		for _, name := range []string{"judge", "task", "brainstorm"} {
			t.Run(name, func(t *testing.T) {
				var w *judgeWorkspace
				var closeWorkspace func(context.Context) error
				var contextFiles []string
				switch name {
				case "judge":
					w, err = service.openJudgeWorkspace(t.Context(), store.JudgeRequest{}, judgeContext{Repository: repo.Dir, Commit: commit, Source: "pinned-result-evidence", Comments: []JudgeComment{{Body: "pinned-discussion-evidence"}}})
					contextFiles = []string{"result.md", "discussion.md"}
				case "task":
					w, err = taskRunner.openTaskAdvisoryWorkspace(t.Context(), taskdiscussion.RunRequest{Basis: taskdiscussion.Basis{Commit: commit}, Context: json.RawMessage(`[]`)}, TaskAdvisoryGuidance{RepositoryPath: repo.Dir})
					contextFiles = []string{"task.json"}
				case "brainstorm":
					var scan *brainstormScanWorkspace
					scan, err = scanRunner.openWorkspace(t.Context(), store.Repo{Path: repo.Dir, BaseBranch: repo.Branch()}, brainstorm.RunRequest{ContextFiles: map[string][]byte{"index.json": []byte(`{"pinned":true}`)}})
					if scan != nil {
						w, closeWorkspace = scan.judgeWorkspace, scan.close
					}
					contextFiles = []string{"brainstorm/index.json"}
				}
				if err != nil {
					t.Fatal(err)
				}
				if closeWorkspace == nil {
					closeWorkspace = w.close
				}
				t.Cleanup(func() { _ = closeWorkspace(context.Background()) })
				for _, dir := range []string{w.root, filepath.Dir(w.root)} {
					info, statErr := os.Stat(dir)
					if statErr != nil || info.Mode().Perm() != 0700 {
						t.Fatalf("private workspace mode: %v %v", info, statErr)
					}
				}
				launch, e := agent.NewMCPLaunchSpec("/usr/bin/false", filepath.Join(w.root, "descriptor.json"), "evidence-main-path", agent.JudgeToolNames()...)
				if e != nil {
					t.Fatal(e)
				}
				payload, e := json.Marshal(advisoryFixtureInput{Repo: w.repo, Context: w.context, Files: contextFiles})
				if e != nil {
					t.Fatal(e)
				}
				fixture := advisoryFixtureBinary(t)
				runner, e := codex.New(codex.Options{Paths: paths, Codex: config.Codex{Binary: fixture, TimeoutSeconds: 20}, Model: "gpt-6-astra", Environ: []string{"PATH=/usr/bin:/bin", "HOME=" + paths.Home()}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
				if e != nil {
					t.Fatal(e)
				}
				result, e := runner.RunJudge(t.Context(), agent.JudgeRequest{Invocation: agent.DoctorRequest{Attempt: "evidence-main-path", Model: "gpt-6-astra", Prompt: string(payload), WorkingDirectory: w.repo, ReadableDirectories: []string{w.context}, MCPLaunch: launch}, Thinking: "high"})
				if e != nil || result.ProviderVersion != "0.160.0" {
					t.Fatalf("native evidence launch: %+v %v", result, e)
				}
				if e = closeWorkspace(t.Context()); e != nil {
					t.Fatal(e)
				}
				if _, e = os.Stat(w.root); !errors.Is(e, os.ErrNotExist) {
					t.Fatalf("workspace retained: %v", e)
				}
				if count := strings.Count(repo.Git("worktree", "list", "--porcelain"), "worktree "); count != 1 {
					t.Fatalf("worktree registration retained: %d", count)
				}
			})
		}
	})
	t.Run("judge retained result", TestJudgeNativeCodexSharedService)
	t.Run("task retained result", TestTaskAdvisoryRunnerBoundBrokerAndLostReplyRecovery)
	t.Run("brainstorm retained result", TestBrainstormScanRunnerReadOnlyRunAndReceiptRecovery)
}

type advisoryFixtureInput struct {
	Repo, Context string
	Files         []string
}

func advisoryFixtureBinary(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "advisory-codex-fixture")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	script := "#!/bin/sh\nexec " + quote(executable) + " -test.run=^TestAdvisoryNativeFixtureProcess$ -- lf-advisory-fixture \"$@\"\n"
	if err = os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return binary
}

func TestAdvisoryNativeFixtureProcess(t *testing.T) {
	marker := slices.Index(os.Args, "lf-advisory-fixture")
	if marker < 0 {
		return
	}
	args := os.Args[marker+1:]
	if slices.Contains(args, "--version") {
		fmt.Println("codex-cli 0.160.0")
		os.Exit(0)
	}
	if slices.Equal(args, []string{"debug", "models", "--bundled"}) {
		fmt.Println(`{"models":[{"slug":"gpt-6-astra","shell_type":"shell_command","supported_reasoning_levels":[{"effort":"high"}]}]}`)
		os.Exit(0)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	var q advisoryFixtureInput
	if err = json.Unmarshal(input, &q); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(q.Repo, "evidence.txt"))
	if err != nil || string(data) != "pinned-evidence\n" {
		t.Fatalf("pinned checkout: %q %v", data, err)
	}
	for _, file := range q.Files {
		data, err = os.ReadFile(filepath.Join(q.Context, filepath.FromSlash(file)))
		if err != nil || len(data) == 0 {
			t.Fatalf("prepared context %s: %v", file, err)
		}
	}
	var policy string
	for _, arg := range args {
		if strings.HasPrefix(arg, "permissions.factory_judge.filesystem=") {
			policy = strings.TrimPrefix(arg, "permissions.factory_judge.filesystem=")
		}
	}
	if policy == "" || !slices.Contains(args, "permissions.factory_judge.network.enabled=false") {
		t.Fatal("restricted native policy missing")
	}
	// Paths are JSON-quoted TOML keys; this fixture checks the actual launch
	// representation rather than reconstructing the production deny set.
	entries := map[string]string{}
	for rest := strings.TrimSuffix(strings.TrimPrefix(policy, "{"), "}"); rest != ""; {
		var key string
		decoder := json.NewDecoder(strings.NewReader(rest))
		if err = decoder.Decode(&key); err != nil {
			t.Fatal(err)
		}
		rest = rest[decoder.InputOffset():]
		if !strings.HasPrefix(rest, "=") {
			t.Fatal("invalid policy")
		}
		rest = rest[1:]
		var value string
		decoder = json.NewDecoder(strings.NewReader(rest))
		if err = decoder.Decode(&value); err != nil {
			t.Fatal(err)
		}
		rest = rest[decoder.InputOffset():]
		rest = strings.TrimPrefix(rest, ",")
		entries[key] = value
	}
	for _, required := range []string{q.Repo, q.Context} {
		canonical, e := filepath.EvalSymlinks(required)
		if e != nil {
			t.Fatal(e)
		}
		if entries[canonical] != "read" {
			t.Fatalf("required read missing: %s", canonical)
		}
		for denied, mode := range entries {
			if mode != "deny" {
				continue
			}
			resolved, e := filepath.EvalSymlinks(denied)
			if e != nil {
				resolved = filepath.Clean(denied)
			}
			rel, e := filepath.Rel(resolved, canonical)
			if e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
				t.Fatalf("read root %s overlaps denied root %s", canonical, resolved)
			}
		}
	}
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`)
	os.Exit(0)
}
