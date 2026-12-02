package turn

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/store"
)

// stepTo runs the graph until the instance rests on the named node.
func (f *flowFixture) stepTo(node string) {
	f.t.Helper()
	for range 40 {
		if f.currentNode() == node {
			return
		}
		if _, err := f.step(); err != nil {
			f.t.Fatal(err)
		}
	}
	f.t.Fatalf("never reached %s", node)
}

func (f *flowFixture) reviewRows() map[string]store.ValidateReview {
	f.t.Helper()
	rows, err := f.db.ListValidateReviews(f.t.Context(), f.instance.ID, f.base)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]store.ValidateReview{}
	for _, r := range rows {
		out[r.Role] = r
	}
	return out
}

// A reviewer without a slot makes the step return retry; the next dispatch
// starts it once.
func TestValidateReviewWithLimitedSlotsRetriesAndNeverStartsAReviewerTwice(t *testing.T) {
	f := newFlowFixture(t)
	f.slots.free = 0
	f.stepTo("review")
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "retry" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	f.slots.free = 1
	if res, err = f.step(); err != nil || res.Activity.Outcome != "done" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	if got := strings.Join(f.reviewers.roles(), ","); got != agent.ReviewRoleReviewer {
		t.Fatalf("started %s", got)
	}
	if f.slots.free != 1 {
		t.Fatalf("slots leaked: %d free", f.slots.free)
	}
	f.runToEnd()
	if f.final() != "assessed" || len(f.reviewers.roles()) != 1 {
		t.Fatalf("final %s started %v", f.final(), f.reviewers.roles())
	}
}

// AC-005: with no free slot at all nothing starts and no checkout is spent.
func TestValidateReviewWithNoSlotStartsNothing(t *testing.T) {
	f := newFlowFixture(t)
	f.slots.free = 0
	f.stepTo("review")
	opened := f.suiteRepo.begun
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "retry" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	if len(f.reviewers.roles()) != 0 || f.suiteRepo.begun != opened || f.currentNode() != "review" {
		t.Fatalf("started %v checkouts %d->%d at %s", f.reviewers.roles(), opened, f.suiteRepo.begun, f.currentNode())
	}
}

// A lost reply is resolved through the retained result before any retry.
func TestValidateReviewLostReplyIsRecoveredNotRerun(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	attempt := validateReviewAttempt(f.instance.ID, agent.ReviewRoleReviewer, f.base)
	var runs int
	f.reviewers.run = func(req ValidateReviewRequest) (*agentresult.Result, error) {
		runs++
		f.reviewers.mu.Lock()
		f.reviewers.retained[req.Attempt] = goodReview(req)
		f.reviewers.mu.Unlock()
		return nil, errors.New("connection reset after the submit")
	}
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "done" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	row := f.reviewRows()[agent.ReviewRoleReviewer]
	if row.State != store.ReviewAccepted || row.Attempt != attempt || runs != 1 {
		t.Fatalf("row %+v runs %d", row, runs)
	}
	if len(f.reviewers.recovered) != 1 || f.reviewers.recovered[0] != attempt {
		t.Fatalf("recovered %v", f.reviewers.recovered)
	}
}

// After a restart a pending row with a retained result is recorded and the
// reviewer is not started again.
func TestValidateReviewAfterRestartReturnsRecordedAndStartsOnlyMissing(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	attempt := validateReviewAttempt(f.instance.ID, agent.ReviewRoleReviewer, f.base)
	if _, _, err := f.db.BeginValidateReview(t.Context(), store.ValidateReview{InstanceID: f.instance.ID, Role: agent.ReviewRoleReviewer, Commit: f.base, Attempt: attempt, StartedAt: f.clock}); err != nil {
		t.Fatal(err)
	}
	f.reviewers.retained[attempt] = goodReview(ValidateReviewRequest{Role: agent.ReviewRoleReviewer, Stories: f.stories, SnapshotID: "commit-" + f.base})
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "done" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	if got := f.reviewers.roles(); len(got) != 0 {
		t.Fatalf("started %v, want none", got)
	}
	if row := f.reviewRows()[agent.ReviewRoleReviewer]; row.State != store.ReviewAccepted {
		t.Fatalf("row %+v", row)
	}
}

// A malformed or failed reviewer result stays unresolved and is never
// satisfied.
func TestValidateUnusableReviewerResultsStayUnresolved(t *testing.T) {
	for name, run := range map[string]func(ValidateReviewRequest) (*agentresult.Result, error){
		store.ReviewMalformed: func(req ValidateReviewRequest) (*agentresult.Result, error) {
			// Claims proof from a command that failed: refused as malformed.
			bad := goodReview(req)
			for i := range bad.Payload.Validate.Stories[0].Criteria {
				bad.Payload.Validate.Stories[0].Criteria[i] = agent.ContributionFinding{Name: bad.Payload.Validate.Stories[0].Criteria[i].Name, Status: "satisfied", Classification: "blocking", Evidence: []agent.EvidenceExplanation{{Summary: "It passes.", CheckIDs: []string{req.Evidence[0].ID}}}}
			}
			return bad, nil
		},
		store.ReviewFailed: func(ValidateReviewRequest) (*agentresult.Result, error) {
			return nil, errors.New("the reviewer crashed")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.suiteExit = func(string) int { return 1 }
			f.reviewers.run = run
			f.runToEnd()
			row := f.reviewRows()[agent.ReviewRoleReviewer]
			if row.State != name || string(row.Findings) != "[]" {
				t.Fatalf("row %+v", row)
			}
			var joined []ValidateJoinedStory
			if err := json.Unmarshal(f.outcome(f.base).Assessment, &joined); err != nil {
				t.Fatal(err)
			}
			j := joined[0]
			if strings.Join(j.Unresolved, ",") != agent.ReviewRoleReviewer {
				t.Fatalf("unresolved %v", j.Unresolved)
			}
			for _, c := range append(j.Criteria, j.Reviews...) {
				if c.Status != "unverified" || !strings.Contains(c.Evidence[0].Summary, "Not reviewed") {
					t.Fatalf("finding %+v", c)
				}
			}
		})
	}
}

// AC-006: a reviewer that cannot finish records failed and leaves its part open.
func TestValidateReviewerThatCannotFinishIsFailed(t *testing.T) {
	f := newFlowFixture(t)
	f.reviewers.run = func(req ValidateReviewRequest) (*agentresult.Result, error) {
		return &agentresult.Result{Outcome: "blocked", Comment: "no", Reason: "the checkout is empty", Payload: agentresult.Payload{Validate: &agentresult.Validate{}}}, nil
	}
	f.runToEnd()
	for role, row := range f.reviewRows() {
		if row.State != store.ReviewFailed || !strings.Contains(row.Reason, "checkout is empty") {
			t.Fatalf("%s %+v", role, row)
		}
	}
	if f.final() != "assessed" {
		t.Fatalf("final %s", f.final())
	}
}

// AC-005: a source change between the suite and the review is drift: nothing is
// reviewed, every part stays unresolved.
func TestValidateReviewOnADriftedCheckoutStartsNobody(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	f.suiteRepo.trees = []string{"tree-other"}
	f.suiteRepo.observed = 0
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "done" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	if len(f.reviewers.roles()) != 0 {
		t.Fatalf("reviewers started on a drifted checkout: %v", f.reviewers.roles())
	}
	for role, row := range f.reviewRows() {
		if row.State != store.ReviewFailed || !strings.Contains(row.Reason, "drift") {
			t.Fatalf("%s %+v", role, row)
		}
	}
}

// #914: a symlink refusal while observing the review checkout is a repository
// finding: every reviewer is recorded as failed with the reason, nobody runs,
// and Validate ends blocked with that reason instead of an unconductable turn.
func TestValidateReviewSymlinkRefusalEndsBlocked(t *testing.T) {
	f := newFlowFixture(t)
	refusal := &git.SourceSymlinkError{Path: "alias/file", Reason: "has a symlink source parent"}
	f.suiteRepo.observeErr = refusal
	nodes := f.runToEnd()
	if f.final() != "blocked" || visits(nodes, "review") != 1 {
		t.Fatalf("path %s final %s", joinNodes(nodes), f.final())
	}
	if len(f.reviewers.roles()) != 0 {
		t.Fatalf("reviewers started on a refused checkout: %v", f.reviewers.roles())
	}
	rows := f.reviewRows()
	if len(rows) != len(ValidateReviewRoles) {
		t.Fatalf("rows %+v", rows)
	}
	for role, row := range rows {
		if row.State != store.ReviewFailed || row.Reason != refusal.Error() {
			t.Fatalf("%s %+v", role, row)
		}
	}
	o := f.outcome(f.base)
	if o.Outcome != store.ValidateBlocked || o.Reason != refusal.Error() {
		t.Fatalf("outcome %+v", o)
	}
}

// Observation failures other than a symlink refusal stay fatal for the review.
func TestValidateReviewObservationFailureStaysFatal(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	cause := errors.New("I/O failure")
	f.suiteRepo.observeErr = cause
	if _, err := f.step(); !errors.Is(err, cause) {
		t.Fatalf("got %v", err)
	}
	if len(f.reviewers.roles()) != 0 {
		t.Fatalf("reviewers started: %v", f.reviewers.roles())
	}
}

// AC-005: a shutdown during the review is not the reviewer's failure.
func TestValidateReviewShutdownLeavesTheRowPending(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	ctx, cancel := context.WithCancel(t.Context())
	f.reviewers.run = func(req ValidateReviewRequest) (*agentresult.Result, error) {
		cancel()
		return nil, ctx.Err()
	}
	_, err := ValidateReviewActivity{b: f.bindings()}.Execute(ctx, f.opts, f.reviewRequest())
	if err == nil {
		t.Fatal("a shutdown was swallowed")
	}
	for role, row := range f.reviewRows() {
		if row.State != store.ReviewPending {
			t.Fatalf("%s was recorded as %s", role, row.State)
		}
	}
}

// #1182 C1: after a failed suite every reviewer gets the failed command's
// output tail under output_tail; passed commands carry none.
func TestValidateReviewEvidenceCarriesTheFailedOutputTail(t *testing.T) {
	f := newFlowFixture(t)
	f.suiteExit = func(string) int { return 1 }
	f.runToEnd()
	if len(f.reviewers.started) == 0 {
		t.Fatal("no reviewer started")
	}
	for _, req := range f.reviewers.started {
		failed := 0
		for _, e := range req.Evidence {
			if e.State == store.SuitePassed {
				if e.OutputTail != "" {
					t.Fatalf("%s: a passed command carries output: %+v", req.Role, e)
				}
				continue
			}
			failed++
			if !strings.Contains(e.OutputTail, "TestTotal") {
				t.Fatalf("%s: the failed command's tail is missing: %+v", req.Role, e)
			}
			raw, err := json.Marshal(e)
			if err != nil || !strings.Contains(string(raw), `"output_tail":`) {
				t.Fatalf("%s: evidence JSON %s %v", req.Role, raw, err)
			}
		}
		if failed == 0 {
			t.Fatalf("%s: no failed evidence: %+v", req.Role, req.Evidence)
		}
	}
	long := strings.Repeat("ä", validateEvidenceTailBytes) + "TestX failed"
	tail := tailText(long, validateEvidenceTailBytes)
	if len(tail) > validateEvidenceTailBytes || !strings.HasSuffix(tail, "TestX failed") || !utf8.ValidString(tail) {
		t.Fatalf("tail is not bounded or not valid UTF-8: %d bytes", len(tail))
	}
}

// #1496: when the suite itself wrote into its checkout, a clean review checkout
// matches the tree the suite started from. The reviewers' reason then says the
// suite changed the tree, not that the checked-out source is untrustworthy.
func TestValidateReviewAfterSuiteWroteIntoTreeNamesTheSuite(t *testing.T) {
	f := newFlowFixture(t)
	f.suiteRepo.trees = []string{"tree-a", "tree-b", "tree-a"}
	f.stepTo("review")
	f.suiteRepo.trees = []string{"tree-a"}
	f.suiteRepo.observed = 0
	res, err := f.step()
	if err != nil || res.Activity.Outcome != "done" {
		t.Fatalf("%+v %v", res.Activity, err)
	}
	rows := f.reviewRows()
	if len(rows) == 0 {
		t.Fatal("no review rows")
	}
	for role, row := range rows {
		if row.State != store.ReviewFailed || !strings.Contains(row.Reason, "the suite changed the source tree while it ran") {
			t.Fatalf("%s %+v", role, row)
		}
	}
}
