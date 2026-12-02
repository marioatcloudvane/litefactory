package turn

import (
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
	"strings"
	"testing"
)

func TestPlanPublishedShortApprovalsResolveOnce(t *testing.T) {
	f, _, base, _ := graphPlanFixture(t, "go")
	executeGraphPlan(t, f, base)
	first := graphPlanState(t, f).Stories[0]
	exact := graphPlanApprove(t, f, base, base.Trigger.CommentID+1)
	exact.Trigger.Body = "/approve-plan"
	exact.Trigger.PlanReply.Body = "/approve-plan"
	exact.Command = ParseCommand(exact.Trigger.Body)
	executeGraphPlan(t, f, exact)
	after := graphPlanState(t, f).Stories[0]
	if after.Stage == first.Stage {
		t.Fatal("bare approval failed to advance the displayed stage")
	}
	binding, err := f.db.GetOwnerDecisionBinding(t.Context(), f.ref().String(), exact.Trigger.CommentID)
	if err != nil {
		t.Fatal(err)
	}
	if binding.Body != "/approve-plan" || !strings.Contains(binding.Normalized, first.Candidate) {
		t.Fatalf("source or exact candidate lost: %+v", binding)
	}
	latest, err := f.db.LatestOwnerDecisionDisplay(t.Context(), f.ref().String(), "/approve-plan")
	if err != nil {
		t.Fatal(err)
	}
	if latest.Resolved {
		t.Fatal("new stage should remain unresolved")
	}
	// The old explicit reference is stale, while the new reference selects only
	// its exact stage; neither command copies the full candidate identifier.
	_, err = f.db.ResolveOwnerDecisionDisplay(t.Context(), f.ref().String(), "/approve-plan", binding.Display.Reference, 0)
	if err == nil {
		t.Fatal("old reference silently selected new stage")
	}
	next := graphPlanApprove(t, f, base, base.Trigger.CommentID+2)
	next.Trigger.Body = "/approve-plan " + latest.Reference
	next.Trigger.PlanReply.Body = next.Trigger.Body
	next.Command = ParseCommand(next.Trigger.Body)
	executeGraphPlan(t, f, next)
	if graphPlanState(t, f).Stories[0].Stage == after.Stage {
		t.Fatal("short reference did not advance exact stage")
	}
}

// #1390: a short approval on the first line with guidance below resolves to
// the displayed command, approves it and keeps the guidance, also on replay.
func TestPlanPublishedShortApprovalWithGuidanceBelow(t *testing.T) {
	for _, form := range []string{"bare", "reference"} {
		t.Run(form, func(t *testing.T) {
			f, _, base, _ := graphPlanFixture(t, "go")
			task := f.ref().String()
			executeGraphPlan(t, f, base)
			first := graphPlanState(t, f).Stories[0]
			shown, err := f.db.ExplicitOwnerDecisionDisplay(t.Context(), task, "/approve-plan", first.Wait.Revision)
			mustProgress(t, err)
			short := "/approve-plan"
			if form == "reference" {
				short += " " + shown.Reference
			}
			body := short + "\n\nNOTE-1390 for the next stage"
			req := withReplyBody(graphPlanApprove(t, f, base, base.Trigger.CommentID+1), body)
			executeGraphPlan(t, f, req)
			after := graphPlanState(t, f).Stories[0]
			if after.Stage == first.Stage || after.ApprovedBy[first.Stage] != planbrief.ApprovalByOwner {
				t.Fatalf("short approval with guidance below did not advance: %+v", after)
			}
			resolved, err := f.db.ExplicitOwnerDecisionDisplay(t.Context(), task, "/approve-plan", first.Wait.Revision)
			mustProgress(t, err)
			if !resolved.Resolved {
				t.Fatal("published decision not resolved")
			}
			want := shown.Target + "\nNOTE-1390 for the next stage"
			for range 2 {
				got, err := ResolvePlanStoryDecision(t.Context(), f.db, task, req.Trigger.CommentID, 7, body, implementClock, "story-001")
				if err != nil || got != want {
					t.Fatalf("replay: %q %v, want %q", got, err, want)
				}
			}
		})
	}
}

func TestPlanReplyToSelectsExactPublishedStoryAndAssembledDecisions(t *testing.T) {
	for _, action := range []string{"/approve-plan", "/approve-plan-set"} {
		t.Run(action, func(t *testing.T) {
			f, _, _, _ := graphPlanFixture(t, "go")
			task := f.ref().String()
			old := store.OwnerDecisionDisplay{TaskRef: task, Action: action, Target: action + " story-001 story old", Revision: "old", PublicationID: 701, CreatedAt: implementClock}
			current := old
			current.Target = action + " story-001 story current"
			current.Revision = "current"
			current.PublicationID = 702
			mustProgress(t, f.db.PutOwnerDecisionDisplay(t.Context(), old))
			mustProgress(t, f.db.PutOwnerDecisionDisplay(t.Context(), current))
			if _, err := ResolvePlanDecision(t.Context(), f.db, task, 901, 42, action, implementClock); err == nil {
				t.Fatal("bare replacement command silently selected latest")
			}
			if _, err := ResolvePlanDecision(t.Context(), f.db, task, 902, 42, action, implementClock, old.PublicationID); err == nil {
				t.Fatal("stale reply-to silently retargeted")
			}
			got, err := ResolvePlanDecision(t.Context(), f.db, task, 903, 42, action, implementClock, current.PublicationID)
			mustProgress(t, err)
			if got != current.Target {
				t.Fatalf("reply-to resolved %q", got)
			}
			retained, err := f.db.GetOwnerDecisionBinding(t.Context(), task, 903)
			mustProgress(t, err)
			if retained.Body != action || retained.ReplyToCommentID != current.PublicationID || retained.Display.PublicationID != current.PublicationID {
				t.Fatalf("reply identity lost: %+v", retained)
			}
			newer := current
			newer.Revision = "newer"
			newer.Target = action + " story-001 story newer"
			newer.PublicationID = 703
			mustProgress(t, f.db.PutOwnerDecisionDisplay(t.Context(), newer))
			replay, err := ResolvePlanDecision(t.Context(), f.db, task, 903, 42, action, implementClock, current.PublicationID)
			mustProgress(t, err)
			if replay != got {
				t.Fatalf("replay expanded against new work: %q", replay)
			}
			if _, err := ResolvePlanDecision(t.Context(), f.db, task, 903, 42, action, implementClock, newer.PublicationID); err == nil {
				t.Fatal("changed reply-to identity accepted on replay")
			}
			if action == "/approve-plan" {
				other := newer
				other.Target = "/approve-plan story-002 story second"
				other.Revision = "second"
				other.PublicationID = 704
				mustProgress(t, f.db.PutOwnerDecisionDisplay(t.Context(), other))
				child, err := ResolvePlanStoryDecision(t.Context(), f.db, task, 904, 42, action, implementClock, "story-001", newer.PublicationID)
				mustProgress(t, err)
				if child != newer.Target {
					t.Fatalf("child explicit identity resolved %q", child)
				}
				if _, err := ResolvePlanStoryDecision(t.Context(), f.db, task, 905, 42, action, implementClock, "story-001", other.PublicationID); err == nil {
					t.Fatal("another story's publication selected for child")
				}
			}
		})
	}
}

func TestPlanGraphCarriesExplicitReplyToIntoPublishedResolver(t *testing.T) {
	f, _, base, _ := graphPlanFixture(t, "go")
	executeGraphPlan(t, f, base)
	first := graphPlanState(t, f).Stories[0]
	display, err := f.db.LatestOwnerDecisionDisplay(t.Context(), f.ref().String(), "/approve-plan")
	mustProgress(t, err)
	reply := graphPlanApprove(t, f, base, base.Trigger.CommentID+1)
	reply.Trigger.Body = "/approve-plan"
	reply.Trigger.ReplyToCommentID = display.PublicationID
	reply.Trigger.PlanReply.Body = reply.Trigger.Body
	reply.Command = ParseCommand(reply.Trigger.Body)
	executeGraphPlan(t, f, reply)
	if graphPlanState(t, f).Stories[0].Stage == first.Stage {
		t.Fatal("explicit reply-to did not advance the displayed stage")
	}
	binding, err := f.db.GetOwnerDecisionBinding(t.Context(), f.ref().String(), reply.Trigger.CommentID)
	mustProgress(t, err)
	if binding.ReplyToCommentID != display.PublicationID || binding.Display.ID != display.ID || !strings.Contains(binding.Normalized, first.Candidate) {
		t.Fatalf("Plan caller dropped explicit publication identity: %+v", binding)
	}
}
