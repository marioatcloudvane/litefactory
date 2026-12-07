package agentresult

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
)

var roleDigest = strings.Repeat("ab", 32)

func roleContext(role string) Context {
	checks := map[string]agent.RetainedContributionCheck{
		"pass": {Story: "s1", Revision: roleDigest, SnapshotID: "snap", ImplementationDigest: roleDigest, Executed: true, Passed: true, Retained: true},
		"fail": {Story: "s1", Revision: roleDigest, SnapshotID: "snap", ImplementationDigest: roleDigest, Executed: true, Passed: false, Retained: true},
	}
	return Context{SchemaVersion: SchemaVersion, Mode: "validate", WorkflowVersion: 2, ReviewRole: role, Stories: map[string]agent.ContributionStory{
		"s1": {Revision: roleDigest, SnapshotID: "snap", ImplementationDigest: roleDigest, SnapshotRetained: true, Criteria: []string{"AC-001"}, ExecutionRequired: []string{"AC-001"}, Checks: checks},
	}}
}

func finding(name, status, class string, ids ...string) agent.ContributionFinding {
	if ids == nil {
		ids = []string{}
	}
	return agent.ContributionFinding{Name: name, Status: status, Classification: class, Evidence: []agent.EvidenceExplanation{{Summary: "seen", CheckIDs: ids}}}
}

func assessment(snapshot string, criteria, reviews []agent.ContributionFinding) Result {
	if criteria == nil {
		criteria = []agent.ContributionFinding{}
	}
	return Result{Outcome: "completed", Comment: "Reviewed.", Payload: Payload{Validate: &Validate{Stories: []AssessmentStory{{Story: "s1", SnapshotID: snapshot, Criteria: criteria, Reviews: reviews}}}}}
}

func valid(t *testing.T, r Result, ctx Context) Diagnostics {
	t.Helper()
	return ValidateResult(r, ctx)
}

// The one reviewer covers every criterion and the code review, nothing else.
func TestReviewerCoverage(t *testing.T) {
	full := assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "pass")}, []agent.ContributionFinding{finding("code", "satisfied", "advisory")})
	if d := valid(t, full, roleContext("reviewer")); !d.Valid || !d.Complete {
		t.Errorf("the reviewer's full coverage was refused: %+v", d.Diagnostics)
	}
	for name, r := range map[string]Result{
		"no criteria": assessment("snap", nil, []agent.ContributionFinding{finding("code", "satisfied", "advisory")}),
		"no code":     assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "pass")}, nil),
		"foreign":     assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "pass")}, []agent.ContributionFinding{finding("code", "satisfied", "advisory"), finding("plan", "satisfied", "advisory")}),
	} {
		if d := valid(t, r, roleContext("reviewer")); d.Valid {
			t.Errorf("%s was accepted", name)
		}
	}
}

// AC-006: a criterion is satisfied only by citing a passed command of the same
// snapshot; the snapshot must be the tested commit's.
func TestReviewerProofRules(t *testing.T) {
	ctx := roleContext("reviewer")
	reviews := []agent.ContributionFinding{finding("code", "unverified", "advisory")}
	cases := map[string]struct {
		r    Result
		want bool
	}{
		"passed command":        {assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "pass")}, reviews), true},
		"failed command":        {assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "fail")}, reviews), false},
		"no command":            {assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking")}, reviews), false},
		"invented command":      {assessment("snap", []agent.ContributionFinding{finding("AC-001", "satisfied", "blocking", "made-up")}, reviews), false},
		"unverified":            {assessment("snap", []agent.ContributionFinding{finding("AC-001", "unverified", "blocking")}, reviews), true},
		"unmet":                 {assessment("snap", []agent.ContributionFinding{finding("AC-001", "unmet", "blocking", "fail")}, reviews), true},
		"another snapshot":      {assessment("other", []agent.ContributionFinding{finding("AC-001", "unverified", "blocking")}, reviews), false},
		"an advisory criterion": {assessment("snap", []agent.ContributionFinding{finding("AC-001", "unverified", "advisory")}, reviews), false},
	}
	for name, c := range cases {
		if d := valid(t, c.r, ctx); d.Valid != c.want {
			t.Errorf("%s: valid=%v want %v: %+v", name, d.Valid, c.want, d.Diagnostics)
		}
	}
}

func nodeJSON(t *testing.T, response string, r Result) []byte {
	t.Helper()
	raw, err := json.Marshal(ResearchNode{Version: 1, Response: response, Result: r})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeValidateNode(t *testing.T) {
	review := assessment("snap", nil, []agent.ContributionFinding{finding("code", "satisfied", "advisory")})
	if _, d := DecodeValidateNode(nodeJSON(t, "done", review), roleContext("reviewer")); !d.Valid {
		t.Fatalf("a finished review was refused: %+v", d.Diagnostics)
	}
	if _, d := DecodeValidateNode(nodeJSON(t, "approved", review), roleContext("reviewer")); d.Valid {
		t.Error("approved was accepted as a reviewer response")
	}
	unfinished := Result{Outcome: "blocked", Comment: "x", Reason: "r", Payload: Payload{Validate: &Validate{}}}
	if _, d := DecodeValidateNode(nodeJSON(t, "blocked", unfinished), roleContext("reviewer")); !d.Valid {
		t.Fatalf("a blocked review was refused: %+v", d.Diagnostics)
	}
	if _, d := DecodeValidateNode(nodeJSON(t, "done", unfinished), roleContext("reviewer")); d.Valid {
		t.Error("done was accepted for a blocked review")
	}
	other := roleContext("reviewer")
	other.Mode = "spike"
	if _, d := DecodeValidateNode(nodeJSON(t, "done", review), other); d.Valid {
		t.Error("a Spike invocation decoded as Validate")
	}
}

// The answer step carries its answer in the comment and no assessment.
func TestAnswerRoleTakesNoAssessment(t *testing.T) {
	ctx := Context{SchemaVersion: SchemaVersion, Mode: "validate", WorkflowVersion: 2, AnswerRole: true}
	answer := Result{Outcome: "completed", Comment: "It fails on main too.", Payload: Payload{Validate: &Validate{}}}
	if d := ValidateResult(answer, ctx); !d.Valid {
		t.Fatalf("answer refused: %+v", d.Diagnostics)
	}
	answer.Payload.Validate.Stories = []AssessmentStory{{Story: "s1"}}
	if d := ValidateResult(answer, ctx); d.Valid {
		t.Fatal("an answer with an assessment was accepted")
	}
}
