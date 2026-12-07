package turn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/store"
)

// A passed suite goes straight to the one review and ends assessed.
func TestValidatePassedSuiteEndsAssessed(t *testing.T) {
	f := newFlowFixture(t)
	nodes := f.runToEnd()
	if got := joinNodes(nodes); got != "suite>review>outcome" {
		t.Fatalf("path %s", got)
	}
	if f.final() != "assessed" {
		t.Fatalf("final %s", f.final())
	}
	if len(f.suiteCommands) != 3 {
		t.Fatalf("the suite ran %d commands", len(f.suiteCommands))
	}
	o := f.outcome(f.base)
	if o.Outcome != store.ValidateAssessed || o.Handback != nil {
		t.Fatalf("outcome %+v", o)
	}
	var joined []ValidateJoinedStory
	if err := json.Unmarshal(o.Assessment, &joined); err != nil || len(joined) != 1 || len(joined[0].Criteria) != 2 || len(joined[0].Reviews) != 1 || len(joined[0].Unresolved) != 0 {
		t.Fatalf("joined %s %v", o.Assessment, err)
	}
	for _, c := range joined[0].Criteria {
		if c.Status != "satisfied" || len(c.Evidence[0].CheckIDs) != 1 {
			t.Fatalf("a passed suite command must prove the criterion: %+v", c)
		}
	}
}

// One read-only reviewer, in one run slot, on a checkout of the tested commit.
func TestValidateReviewStartsOneReadOnlyReviewer(t *testing.T) {
	f := newFlowFixture(t)
	f.runToEnd()
	roles := f.reviewers.roles()
	if len(roles) != 1 || roles[0] != agent.ReviewRoleReviewer || f.slots.took != 1 {
		t.Fatalf("roles %v slots taken %d", roles, f.slots.took)
	}
	r := f.reviewers.started[0]
	if r.Access != "read" || r.Commit != f.base || r.Checkout != "/scratch" || r.Scope.WriteAccess || r.Scope.ReviewRole != agent.ReviewRoleReviewer {
		t.Fatalf("reviewer %+v", r)
	}
	if f.suiteRepo.closed != f.suiteRepo.begun {
		t.Fatalf("checkouts opened %d closed %d", f.suiteRepo.begun, f.suiteRepo.closed)
	}
}

// A failed suite is reported, never repaired: the run ends handed back with the
// failing command and its output.
func TestValidateFailedSuiteIsReportedNotRepaired(t *testing.T) {
	f := newFlowFixture(t)
	f.suiteExit = func(string) int { return 1 }
	nodes := f.runToEnd()
	if got := joinNodes(nodes); got != "suite>review>outcome" {
		t.Fatalf("path %s", got)
	}
	o := f.outcome(f.base)
	if o.Outcome != store.ValidateHandedBack {
		t.Fatalf("outcome %+v", o)
	}
	var h ValidateHandback
	if err := json.Unmarshal(o.Handback, &h); err != nil || len(h.Failures) != 1 || h.Failures[0].Command != "full-one" || !strings.Contains(h.Failures[0].OutputTail, "FAIL: TestTotal") {
		t.Fatalf("handback %s %v", o.Handback, err)
	}
	if f.head() != f.base {
		t.Fatal("Validate changed the branch")
	}
}

// A blocked suite still gets the review and ends blocked with its reason.
func TestValidateBlockedSuiteEndsBlocked(t *testing.T) {
	f := newFlowFixture(t)
	f.suiteExit = func(string) int { return 2 }
	nodes := f.runToEnd()
	if f.final() != "blocked" || visits(nodes, "review") != 1 {
		t.Fatalf("path %s final %s", joinNodes(nodes), f.final())
	}
	o := f.outcome(f.base)
	if o.Outcome != store.ValidateBlocked || !strings.Contains(o.Reason, "check infrastructure failure") {
		t.Fatalf("outcome %+v", o)
	}
	var joined []ValidateJoinedStory
	_ = json.Unmarshal(o.Assessment, &joined)
	for _, c := range joined[0].Criteria {
		if c.Status == "satisfied" {
			t.Fatalf("a blocked suite proved a criterion: %+v", c)
		}
	}
}

// A finished suite result for the commit is reused without running again.
func TestValidateFinishedSuiteResultIsReusedWithoutRunning(t *testing.T) {
	f := newFlowFixture(t)
	run, err := f.db.BeginSuiteRun(t.Context(), store.SuiteRun{InstanceID: f.instance.ID, Node: "suite", Commit: f.base, RecipeDigest: "r", TreeBefore: "tree-a", StartedAt: f.clock})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.FinishSuiteRun(t.Context(), run.ID, store.SuitePassed, "tree-a", "", f.clock); err != nil {
		t.Fatal(err)
	}
	f.runToEnd()
	if len(f.suiteCommands) != 0 || f.final() != "assessed" {
		t.Fatalf("the suite ran %d commands; final %s", len(f.suiteCommands), f.final())
	}
}

// The outcome never says accepted or approved, and it is recorded once.
func TestValidateOutcomeIsRecordedOnceAndNeverApproves(t *testing.T) {
	f := newFlowFixture(t)
	f.suiteExit = func(string) int { return 1 }
	f.runToEnd()
	o := f.outcome(f.base)
	text := strings.ToLower(string(o.Assessment) + string(o.Handback) + o.Reason + o.Outcome)
	for _, word := range []string{"accepted", "approved"} {
		if strings.Contains(text, word) {
			t.Fatalf("the outcome says %q: %s", word, text)
		}
	}
	latest, err := f.db.LatestValidateOutcome(t.Context(), f.instance.ID)
	if err != nil || latest.ID != o.ID || latest.Commit != f.base {
		t.Fatalf("latest %+v %v", latest, err)
	}
}
