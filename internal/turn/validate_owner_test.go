package turn

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/store"
)

// mixedReview satisfies AC-001, leaves AC-002 for the owner's check and reports
// the code review as an advisory note.
func mixedReview(req ValidateReviewRequest) (*agentresult.Result, error) {
	res := goodReview(req)
	for si := range res.Payload.Validate.Stories {
		s := &res.Payload.Validate.Stories[si]
		for i := range s.Criteria {
			if s.Criteria[i].Name == "AC-002" {
				s.Criteria[i].Status = "unverified"
				s.Criteria[i].Evidence = []agent.EvidenceExplanation{{Summary: "Open the page and look.", CheckIDs: []string{}}}
			}
		}
		for i := range s.Reviews {
			if s.Reviews[i].Name == "code" {
				s.Reviews[i].Status = "unmet"
			}
		}
	}
	return res, nil
}

func (o *ownerFixture) mixed() {
	o.reviewers.run = mixedReview
	o.toOwner()
}

// blockingReview leaves AC-002 unmet and, when code is set, reports the code
// review as a blocking defect.
func blockingReview(code bool) func(ValidateReviewRequest) (*agentresult.Result, error) {
	return func(req ValidateReviewRequest) (*agentresult.Result, error) {
		res := goodReview(req)
		for si := range res.Payload.Validate.Stories {
			s := &res.Payload.Validate.Stories[si]
			for i := range s.Criteria {
				if s.Criteria[i].Name == "AC-002" {
					s.Criteria[i].Status = "unmet"
					s.Criteria[i].Evidence = []agent.EvidenceExplanation{{Summary: "app/app.go:3 Total returns 9; AC-002 needs 10.", CheckIDs: []string{}}}
				}
			}
			for i := range s.Reviews {
				if code && s.Reviews[i].Name == "code" {
					s.Reviews[i].Status, s.Reviews[i].Classification = "unmet", "blocking"
					s.Reviews[i].Evidence = []agent.EvidenceExplanation{{Summary: "app/app.go:3 the golden-output test is missing.", CheckIDs: []string{}}}
				}
			}
		}
		return res, nil
	}
}

// resolveOutcomes lists the outcomes of the resolve step, in order.
func (o *ownerFixture) resolveOutcomes() []string {
	o.t.Helper()
	attempts, err := o.db.ListGraphNodeAttempts(o.t.Context(), o.instance.ID)
	if err != nil {
		o.t.Fatal(err)
	}
	var out []string
	for _, a := range attempts {
		if a.Node == "owner_resolve" {
			out = append(out, a.Outcome)
		}
	}
	return out
}

func (f *flowFixture) currentNode() string {
	inst, err := f.db.GetGraphInstance(f.t.Context(), f.instance.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return inst.CurrentNode
}

// ship is the plain owner reply that ships the waiting report.
func (o *ownerFixture) ship() string { return "ship" }

// reportText is the one Validate report comment as the forge holds it.
func (o *ownerFixture) reportText() string {
	o.t.Helper()
	r, err := o.db.GetValidateReport(o.t.Context(), o.instance.ID)
	if err != nil {
		o.t.Fatal(err)
	}
	for _, c := range o.forge.comments {
		if c.ID == r.CommentID {
			return c.Body
		}
	}
	o.t.Fatalf("no report comment %d", r.CommentID)
	return ""
}

var digestPattern = regexp.MustCompile(`[0-9a-f]{40,64}`)

// A green run writes one short report: green, every criterion met, ship next,
// and no full hashes or digests in the visible text.
func TestOwnerGreenReportIsShort(t *testing.T) {
	o := newOwnerFixture(t)
	o.toOwner()
	text := o.reportText()
	for _, want := range []string{"🟢 **Validate: green**", "Tests passed.", "2 of 2 acceptance criteria met.", "`AC-001` met", "Reply `ship`"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	visible := text
	if i := strings.Index(visible, "<!--"); i >= 0 {
		visible = visible[:i]
	}
	if digestPattern.MatchString(visible) {
		t.Errorf("report shows a full hash or digest:\n%s", text)
	}
	if n := strings.Count(text, "\n"); n > 25 {
		t.Errorf("report has %d lines:\n%s", n, text)
	}
}

// A failed suite: red, the failing command with the end of its output, and
// /validate-implement as the next step.
func TestOwnerFailedSuiteReportShowsTheFailure(t *testing.T) {
	o := newOwnerFixture(t)
	o.suiteExit = func(string) int { return 1 }
	o.toOwner()
	text := o.reportText()
	for _, want := range []string{"🔴 **Validate: red**", "Tests failed (1 command).", "`full-one` exited 1", "FAIL: TestTotal", "`/validate-implement`"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
}

// The plain word ship pushes, opens the pull request, merges and closes; the
// run ends delivered.
func TestOwnerShipWordDelivers(t *testing.T) {
	o := newOwnerFixture(t)
	o.readyToPush()
	o.say("ship")
	if got := o.currentNode(); got != "delivered" {
		t.Fatalf("node %s, outcomes %v, notice %q", got, o.resolveOutcomes(), o.notice())
	}
	if len(o.forge.pushes) != 1 || o.forge.pushes[0] != o.base || len(o.forge.merges) != 1 || len(o.forge.issueCloses) == 0 {
		t.Fatalf("pushes %v merges %v closes %v", o.forge.pushes, o.forge.merges, o.forge.issueCloses)
	}
}

// /validate-ship needs no revision and no reason, and ships over red findings:
// the owner decides.
func TestOwnerBareValidateShipShipsOverOpenChecks(t *testing.T) {
	o := newOwnerFixture(t)
	o.mixed()
	if o.state().Green {
		t.Fatal("a pending owner check left the run green")
	}
	o.say(ValidateShipCommand)
	if got := o.currentNode(); got != "delivered" {
		t.Fatalf("node %s, notice %q", got, o.notice())
	}
}

// Someone else's ship changes nothing.
func TestOwnerNonOwnerShipChangesNothing(t *testing.T) {
	o := newOwnerFixture(t)
	o.readyToPush()
	o.reply(ownerTestID+1, "ship")
	o.toOwner()
	if len(o.forge.pushes) != 0 || !strings.Contains(o.notice(), "Only the owner") {
		t.Fatalf("pushes %v notice %q", o.forge.pushes, o.notice())
	}
}

// A branch that moved after the test is never delivered.
func TestOwnerMovedHeadIsStaleAndNothingIsPushed(t *testing.T) {
	o := newOwnerFixture(t)
	o.readyToPush()
	o.write("app/extra.go", "package app\n")
	if _, err := o.wt.Commit(t.Context(), gitCommitOptions()); err != nil {
		t.Fatal(err)
	}
	o.say("ship")
	if len(o.forge.pushes) != 0 || !strings.Contains(o.notice(), "Only the tested commit can be delivered") {
		t.Fatalf("pushes %v notice %q", o.forge.pushes, o.notice())
	}
	if out := o.resolveOutcomes(); out[len(out)-1] != "stale" {
		t.Fatalf("outcomes %v", out)
	}
}

// An owner check needs no revision and no note; the bare criterion name works
// when one story has it.
func TestOwnerCheckRecordsAVerdict(t *testing.T) {
	o := newOwnerFixture(t)
	o.mixed()
	o.say(ValidateCheckCommand + " AC-002 pass")
	st := o.state()
	f, ok := st.finding("story-002:AC-002")
	if !ok || f.State != findingOwnerPassed || f.Verdict == nil || f.Verdict.Evidence == "" {
		t.Fatalf("finding %+v notice %q", f, o.notice())
	}
	if !strings.Contains(o.reportText(), "you checked it: pass") {
		t.Fatalf("report:\n%s", o.reportText())
	}
}

// A plain question gets one read-only answer with the next wait; it records
// and permits nothing.
func TestOwnerPlainQuestionIsAnsweredAndDecidesNothing(t *testing.T) {
	o := newOwnerFixture(t)
	o.mixed()
	o.say("Why is AC-002 still open?")
	if len(o.answers.asked) != 1 {
		t.Fatalf("answer agent asked %d times", len(o.answers.asked))
	}
	q := o.answers.asked[0]
	if !q.Scope.AnswerRole || q.Checkout == "" || !strings.HasSuffix(q.Node, ":validate-answer") || !strings.Contains(q.Prompt, "Why is AC-002 still open?") {
		t.Fatalf("request %+v", q)
	}
	var ask string
	for _, c := range o.forge.comments {
		if strings.Contains(c.Body, "**Answer:**") {
			ask = c.Body
		}
	}
	if !strings.Contains(ask, "needs a person to open the page") || !strings.Contains(ask, "decides and permits nothing") {
		t.Fatalf("no answer posted:\n%s", ask)
	}
	st := o.state()
	if f, _ := st.finding("story-002:AC-002"); f.Verdict != nil || len(o.forge.pushes) != 0 {
		t.Fatalf("a question recorded something: %+v pushes %v", f, o.forge.pushes)
	}
	if out := o.resolveOutcomes(); out[len(out)-1] != "answer" {
		t.Fatalf("outcomes %v", out)
	}
	// The next reply still works.
	o.say("ship")
	if o.currentNode() != "delivered" {
		t.Fatalf("node %s notice %q", o.currentNode(), o.notice())
	}
}

// A refused reply says why and how to go on, and changes nothing.
func TestOwnerUnknownReplyIsRefusedWithHelp(t *testing.T) {
	o := newOwnerFixture(t)
	o.readyToPush()
	o.say(ValidateCheckCommand + " AC-999 pass")
	if !strings.Contains(o.notice(), "not an acceptance criterion") || len(o.forge.pushes) != 0 {
		t.Fatalf("notice %q", o.notice())
	}
}

// A failed merge stops the ship; a second ship continues at the merge and
// does not push again.
func TestOwnerShipResumesAtTheFailedStep(t *testing.T) {
	o := newOwnerFixture(t)
	o.readyToPush()
	o.forge.mergeErr = errors.New("merge refused")
	o.say("ship")
	if len(o.forge.pushes) != 1 || !strings.Contains(o.notice(), "Ship stopped at merge") {
		t.Fatalf("pushes %v notice %q", o.forge.pushes, o.notice())
	}
	o.forge.mergeErr = nil
	o.say("ship")
	if got := o.currentNode(); got != "delivered" || len(o.forge.pushes) != 1 {
		t.Fatalf("node %s pushes %v notice %q", got, o.forge.pushes, o.notice())
	}
}

// A blocking code review keeps the report red and goes back to Implement
// with the reviewer's text.
func TestOwnerBlockingReviewIsRedAndSentBack(t *testing.T) {
	o := newOwnerFixture(t)
	o.reviewers.run = blockingReview(true)
	o.toOwner()
	st := o.state()
	if st.Green || len(st.implementTargets()) != 1 {
		t.Fatalf("green %v targets %+v", st.Green, st.implementTargets())
	}
	text := o.reportText()
	for _, want := range []string{"🔴", "`AC-002` not met", "golden-output test is missing", "`/validate-implement`"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	_ = store.EffectPush
}
