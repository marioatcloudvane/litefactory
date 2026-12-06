package turn

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/redact"
	"github.com/cloudvane/litefactory/internal/ticket"
)

// rewritingPlanTickets stores story prose the way Linear rewrites Markdown
// (MAR-157, MAR-158): the references &#60; and &lt; as a bare '<', '-' list
// markers as '*', '_' and &#95; as \_.
// Factory marker lines stay exact, as the metadata footer keeps them.
type rewritingPlanTickets struct{ *normalizedPlanTickets }

func (f rewritingPlanTickets) UpdateContent(_ context.Context, ref ticket.Ref, revision string, title, body redact.Body) (ticket.Snapshot, error) {
	if ref != f.child.Ref || revision != f.child.Revision {
		return ticket.Snapshot{}, &ticket.Failure{Kind: ticket.Conflict, Operation: "update content", Cause: errors.New("content base changed")}
	}
	f.updates++
	lines := strings.Split(body.String(), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "<!--") {
			continue
		}
		line = strings.ReplaceAll(strings.ReplaceAll(line, "&#60;", "<"), "&lt;", "<")
		line = strings.ReplaceAll(strings.ReplaceAll(line, "&#95;", "_"), "_", `\_`)
		if strings.HasPrefix(line, "- ") {
			line = "* " + line[2:]
		}
		lines[i] = line
	}
	f.child = f.snapshot("child", title.String(), strings.Join(lines, "\n"))
	return f.child, nil
}

// The tracker is the source of truth (#1584): a Plan story write that Linear
// stores in its own Markdown form succeeds, the recorded revision is the one of
// what Linear stored, the next write sees no owner edit, and a real owner edit
// still stops the next write without overwriting the owner's text.
func TestPlanStoryTrackerIsSourceOfTruth(t *testing.T) {
	h, _, a, r, _ := planBoundarySetup(t)
	remote := &normalizedPlanTickets{attached: true}
	remote.parent = remote.snapshot("parent", "Parent", "Parent body")
	bridge := &TicketPlanBridge{DB: h.DB, Tickets: rewritingPlanTickets{remote}}
	parent, err := bridge.bind(t.Context(), remote.parent)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := compatibilityIssue(t.Context(), h.DB, parent)
	if err != nil {
		t.Fatal(err)
	}
	a.ParentID, a.ParentNumber = legacy.ID, legacy.Number
	a.Repo = github.Repo{Owner: "team", Name: "project"}
	h.Forge = bridge
	remote.child = remote.snapshot("child", "Drafting", planStoryMarker(a, a.SelectedKey)+"\nDrafting")
	child, err := compatibilityIssue(t.Context(), h.DB, remote.child)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.DB.ReservePlanStory(t.Context(), a.Parent, a.SelectedKey); err != nil {
		t.Fatal(err)
	}
	if err = h.DB.BindPlanStoryShell(t.Context(), a.Parent, a.SelectedKey, child.ID, child.Number, PlanIssueRevision(child.Title, child.Body)); err != nil {
		t.Fatal(err)
	}
	r.Draft.Problem = "Rows with amount < 10 and snake_case keys"
	stored := func(want string) {
		t.Helper()
		fetched, err := bridge.GetIssue(t.Context(), a.Repo, child.Number)
		if err != nil {
			t.Fatal(err)
		}
		draft, err := h.DB.GetPlanStoryDraft(t.Context(), a.Parent, a.SelectedKey)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fetched.Body, "amount < ") || draft.Revision != PlanIssueRevision(fetched.Title, fetched.Body) || draft.Revision != want {
			t.Fatalf("recorded revision is not the stored issue's: %+v\n%s\n%s", draft, PlanIssueRevision(fetched.Title, fetched.Body), fetched.Body)
		}
	}
	got := planApply(t, h, a, r, "applied")
	stored(got.Revision)
	r.Operation, r.RequestID, r.ExpectedRevision = "update", "second", got.Revision
	r.Candidate, a.Candidate = "candidate-second", "candidate-second"
	r.ChangedSections = []string{"intent"}
	r.Draft.Problem = "Rows with amount < 20 and snake_case keys"
	got = planApply(t, h, a, r, "applied")
	stored(got.Revision)
	if remote.updates != 2 {
		t.Fatalf("updates = %d, want 2", remote.updates)
	}
	// A real owner edit in Linear between two factory writes.
	owner := remote.child.Body + "\nOwner note"
	remote.child = remote.snapshot("child", remote.child.Title, owner)
	r.RequestID, r.ExpectedRevision = "third", got.Revision
	r.Candidate, a.Candidate = "candidate-third", "candidate-third"
	r.Draft.Problem = "Rows with amount < 30"
	planApply(t, h, a, r, "conflict")
	if remote.updates != 2 || remote.child.Body != owner {
		t.Fatal("owner edit was overwritten")
	}
}

// An update whose response was lost has an unknown outcome. When the story
// then changes, it cannot be told whether only the factory's write landed or the
// owner also edited it; neither the retry nor recovery may adopt the changed
// text as the factory's baseline, or the next draft overwrites the owner's
// edit (#1584 review, the daemon's "unknown outcome" scenario).
func TestPlanStoryLostUpdateThenOwnerEditIsHeld(t *testing.T) {
	h, _, a, r, restart := planBoundarySetup(t)
	remote := &normalizedPlanTickets{attached: true}
	remote.parent = remote.snapshot("parent", "Parent", "Parent body")
	bridge := &TicketPlanBridge{DB: h.DB, Tickets: remote}
	parent, err := bridge.bind(t.Context(), remote.parent)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := compatibilityIssue(t.Context(), h.DB, parent)
	if err != nil {
		t.Fatal(err)
	}
	a.ParentID, a.ParentNumber = legacy.ID, legacy.Number
	a.Repo = github.Repo{Owner: "team", Name: "project"}
	h.Forge = bridge
	remote.child = remote.snapshot("child", "Drafting", planStoryMarker(a, a.SelectedKey)+"\nDrafting")
	child, err := compatibilityIssue(t.Context(), h.DB, remote.child)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.DB.ReservePlanStory(t.Context(), a.Parent, a.SelectedKey); err != nil {
		t.Fatal(err)
	}
	shell := PlanIssueRevision(child.Title, child.Body)
	if err = h.DB.BindPlanStoryShell(t.Context(), a.Parent, a.SelectedKey, child.ID, child.Number, shell); err != nil {
		t.Fatal(err)
	}
	r.Draft.Problem = "Scope unclear"
	remote.loseUpdate = true
	if _, err := h.Apply(t.Context(), a, r); err == nil {
		t.Fatal("lost response was not reported")
	}
	owner := strings.ReplaceAll(remote.child.Body, "Scope unclear", "Owner edited scope")
	if owner == remote.child.Body {
		t.Fatal("fixture lacks the drafted prose")
	}
	remote.child = remote.snapshot("child", remote.child.Title, owner)
	restart()
	bridge.DB = h.DB
	planApply(t, h, a, r, "conflict")
	restart()
	bridge.DB = h.DB
	if err := h.Reconcile(t.Context(), a, 10); err != nil {
		t.Fatal(err)
	}
	draft, err := h.DB.GetPlanStoryDraft(t.Context(), a.Parent, a.SelectedKey)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Revision != shell || draft.Candidate != "" || remote.updates != 1 || remote.child.Body != owner {
		t.Fatalf("owner edit adopted or overwritten: %+v updates=%d", draft, remote.updates)
	}
}

// exactPlanTickets stores the bytes it is sent, as GitHub does.
type exactPlanTickets struct{ *normalizedPlanTickets }

func (f exactPlanTickets) UpdateContent(_ context.Context, ref ticket.Ref, revision string, title, body redact.Body) (ticket.Snapshot, error) {
	if ref != f.child.Ref || revision != f.child.Revision {
		return ticket.Snapshot{}, &ticket.Failure{Kind: ticket.Conflict, Operation: "update content", Cause: errors.New("content base changed")}
	}
	f.updates++
	f.child = f.snapshot("child", title.String(), body.String())
	if f.loseUpdate {
		f.loseUpdate = false
		return ticket.Snapshot{}, errors.New("lost response after mutation")
	}
	return f.child, nil
}

// A lost update response on an otherwise untouched story recovers without a
// second write when the story holds exactly the bytes sent (the daemon's
// "Retry" scenario); the stored issue becomes the baseline.
func TestPlanStoryLostUpdateOfExactBytesRecovers(t *testing.T) {
	h, _, a, r, restart := planBoundarySetup(t)
	remote := &normalizedPlanTickets{attached: true}
	remote.parent = remote.snapshot("parent", "Parent", "Parent body")
	bridge := &TicketPlanBridge{DB: h.DB, Tickets: exactPlanTickets{remote}}
	parent, err := bridge.bind(t.Context(), remote.parent)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := compatibilityIssue(t.Context(), h.DB, parent)
	if err != nil {
		t.Fatal(err)
	}
	a.ParentID, a.ParentNumber = legacy.ID, legacy.Number
	a.Repo = github.Repo{Owner: "team", Name: "project"}
	h.Forge = bridge
	remote.child = remote.snapshot("child", "Drafting", planStoryMarker(a, a.SelectedKey)+"\nDrafting")
	child, err := compatibilityIssue(t.Context(), h.DB, remote.child)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.DB.ReservePlanStory(t.Context(), a.Parent, a.SelectedKey); err != nil {
		t.Fatal(err)
	}
	if err = h.DB.BindPlanStoryShell(t.Context(), a.Parent, a.SelectedKey, child.ID, child.Number, PlanIssueRevision(child.Title, child.Body)); err != nil {
		t.Fatal(err)
	}
	remote.loseUpdate = true
	if _, err := h.Apply(t.Context(), a, r); err == nil {
		t.Fatal("lost response was not reported")
	}
	restart()
	bridge.DB = h.DB
	got := planApply(t, h, a, r, "applied")
	fetched, err := bridge.GetIssue(t.Context(), a.Repo, child.Number)
	if err != nil {
		t.Fatal(err)
	}
	if remote.updates != 1 || got.Revision != PlanIssueRevision(fetched.Title, fetched.Body) {
		t.Fatalf("recovery rewrote or lost the baseline: %+v updates=%d", got, remote.updates)
	}
}
