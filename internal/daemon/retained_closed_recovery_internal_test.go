package daemon

import (
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/naming"
)

// #1549: a retained session on an older ticket connection version whose issue
// a poll already confirmed closed must not be flagged again by every listing's
// retained-session recovery, or each listing spends a pool slot and an issue
// read to retire the same closed issue once more.
func TestRetainedRecoveryDoesNotReflagConfirmedClosedSession(t *testing.T) {
	f, v, q, sessions, _ := recoveryHoldFixture(t)
	ctx := t.Context()
	f.d.instanceID = "retained-closed-test"
	replacement := v
	replacement.Provenance = "explicit"
	replacement.CredentialEnv = "TEST_RECOVERY_TOKEN_ROTATED"
	current, err := f.d.db.SetConnection(ctx, replacement, v.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if current.ID == v.ID {
		t.Fatalf("connection was not replaced: %d", current.ID)
	}
	closed, open := sessions[0], sessions[1]

	if err := f.d.recoverRetainedSessions(ctx, q); err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		got, err := f.d.db.GetSession(ctx, s.ID)
		if err != nil || !got.NeedsPoll {
			t.Fatalf("first recovery did not flag session %d: %+v %v", s.ID, got, err)
		}
	}

	// The poll of the first session confirms its issue closed and retires it.
	got, err := f.d.db.GetSession(ctx, closed.ID)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := naming.ParseRef(got.TaskRef)
	if err != nil {
		t.Fatal(err)
	}
	c := q.candidate(got, ref)
	c.issue = github.Issue{ID: int64(closed.IssueNumber * 10), Number: closed.IssueNumber, State: "closed", Title: "Observed"}
	c.resolved = true
	if task, err := f.d.materialise(ctx, c, time.Now()); err != nil || task != nil {
		t.Fatalf("closed issue materialised: %+v %v", task, err)
	}
	if got, err := f.d.db.GetSession(ctx, closed.ID); err != nil || got.NeedsPoll {
		t.Fatalf("closed session still flagged after its poll: %+v %v", got, err)
	}
	if err := f.d.db.ClearSessionNeedsPoll(ctx, open.ID); err != nil {
		t.Fatal(err)
	}

	// The next listing's recovery.
	if err := f.d.recoverRetainedSessions(ctx, q); err != nil {
		t.Fatal(err)
	}
	if got, err := f.d.db.GetSession(ctx, closed.ID); err != nil || got.NeedsPoll {
		t.Fatalf("confirmed-closed session re-flagged by recovery: %+v %v", got, err)
	}
	if got, err := f.d.db.GetSession(ctx, open.ID); err != nil || !got.NeedsPoll {
		t.Fatalf("open retained session no longer recovered: %+v %v", got, err)
	}
}
