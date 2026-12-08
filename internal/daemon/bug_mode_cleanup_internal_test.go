package daemon

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/turn"
)

type postingReporter struct{ Reporter }

func (postingReporter) ReportTurn(context.Context, turn.Result) (turn.Posted, error) {
	return turn.Posted{CommentID: 1}, nil
}

// A reported run on a standalone Bug task has no mode-selection journal to
// retire: completing its turn must not fail with store: not found (#1573).
func TestCompleteTurnOnBugTaskWithoutModeJournal(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo, err := db.UpsertRepo(t.Context(), store.Repo{
		Path: t.TempDir(), Forge: store.ForgeGitHub, Owner: "acme", Name: "bugs",
		RemoteURL: "git@github.com:acme/bugs.git", BaseBranch: "main",
		FeaturePrefix: "lf", WorktreeRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := db.GetOrCreateSession(t.Context(), repo, 1525)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitWorkflow(t.Context(), store.TaskWorkflowAdmission{SessionID: session.ID, Version: 1, Family: "standalone", Workflow: "bug"}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &Daemon{db: db, reporter: postingReporter{}, instanceID: "bug-cleanup", log: log,
		classifiers: map[agent.Kind]agent.Classifier{"claude": nil}}
	tk := &task{session: session}
	trigger := turn.Trigger{CommentID: 7242733992}
	result := turn.Result{SessionID: session.ID, TriggerCommentID: trigger.CommentID}
	if err := d.completeTurn(t.Context(), tk, trigger, agent.ModeBug, result, log); err != nil {
		t.Fatalf("completing a reported Bug turn: %v", err)
	}
}
