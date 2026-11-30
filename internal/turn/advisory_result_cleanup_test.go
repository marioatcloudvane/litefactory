package turn

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
)

type cleanupFailureJudge struct {
	delegate          recoveryJudgeRunner
	root, repo, clone string
	calls             int
}

func (r *cleanupFailureJudge) RunJudge(ctx context.Context, q agent.JudgeRequest) (agent.JudgeRunResult, error) {
	r.calls++
	r.repo = q.Invocation.WorkingDirectory
	r.root = filepath.Dir(r.repo)
	// A locked registration needs stronger force than the cleanup operation is
	// allowed to use, so this models a real recoverable Git refusal.
	output, err := exec.CommandContext(ctx, "git", "-C", r.clone, "worktree", "lock", r.repo).CombinedOutput()
	if err != nil {
		return agent.JudgeRunResult{}, errors.New(string(output))
	}
	return r.delegate.RunJudge(ctx, q)
}

func TestAdvisoryAcceptedResultSurvivesCleanupFailureAndRetry(t *testing.T) {
	service, request, _ := judgeRecoveryFixture(t)
	fixture := gittest.New(t)
	binary, err := git.Resolve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service.Git, request.Root = binary, fixture.Dir
	var diagnostics bytes.Buffer
	service.Logger = slog.New(slog.NewTextHandler(&diagnostics, nil))
	runner := &cleanupFailureJudge{clone: fixture.Dir}
	service.Providers[agent.Kind("codex")] = runner
	first, err := service.Execute(t.Context(), request)
	if err != nil {
		t.Fatalf("accepted result discarded after cleanup failure: %v", err)
	}
	if !strings.Contains(diagnostics.String(), "cleanup failed") {
		t.Fatal("cleanup failure diagnostic missing")
	}
	// The accepted broker record is authoritative even if cleanup is reported.
	saved, e := service.DB.FindJudgeRequest(t.Context(), request.TicketKey, request.RemoteCommentID)
	if e != nil || decodeJudgeSavedReport(t, saved.Report).Execution != "completed" {
		t.Fatalf("accepted result lost after cleanup failure: %q %v", first, e)
	}
	if _, err = os.Stat(filepath.Join(runner.root, advisoryMetadataName)); err != nil {
		t.Fatalf("retry metadata lost: %v", err)
	}
	again, err := service.Execute(t.Context(), request)
	if err != nil || again == "" || runner.calls != 1 {
		t.Fatalf("accepted result relaunched or replay failed: calls=%d %v", runner.calls, err)
	}
	fixture.Git("worktree", "unlock", runner.repo)
	workspace, err := service.openJudgeWorkspace(t.Context(), store.JudgeRequest{}, judgeContext{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspace.close(context.Background()) }()
	if _, err = os.Stat(runner.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed cleanup was not retried: %v", err)
	}
	if count := strings.Count(fixture.Git("worktree", "list", "--porcelain"), "worktree "); count != 1 {
		t.Fatalf("retry left registered checkout: %d", count)
	}
}
