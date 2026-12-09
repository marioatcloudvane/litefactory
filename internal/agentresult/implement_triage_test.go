package agentresult

import (
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
)

// The test manager's triage verdict is valid only from a coordinator agent with
// a completed result, and each verdict carries the facts it is routed on.
func TestImplementTriageVerdictValidation(t *testing.T) {
	coordinator := Context{SchemaVersion: SchemaVersion, Mode: "implement", WorkflowVersion: 2, CoordinatorRole: true}
	result := func(outcome string, v ImplementTriage) Result {
		r := Result{Outcome: outcome, Comment: "Triaged the failing suite.", Payload: Payload{Implement: &Implement{Triage: &v}}}
		if outcome != "completed" {
			r.Reason = "not finished"
		}
		return r
	}
	product := ImplementTriage{Verdict: TriageProductWrong, Tests: []string{"pkg.TestTP001"}, Reasoning: "The handler returns 500.", Behaviour: "returns 500 on empty input", Criterion: "story-002 AC-001", Location: "internal/x/handler.go:Serve"}
	cases := []struct {
		name  string
		ctx   Context
		r     Result
		valid bool
	}{
		{"test wrong", coordinator, result("completed", ImplementTriage{Verdict: TriageTestWrong, Tests: []string{"a.TestB"}, Reasoning: "The test asserts the old format."}), true},
		{"product wrong", coordinator, result("completed", product), true},
		{"spans stories", coordinator, result("completed", ImplementTriage{Verdict: TriageSpansStories, Tests: []string{"a.TestB"}, Reasoning: "Two stories disagree.", Story: "story-001, story-002"}), true},
		{"flaky with issue", coordinator, result("completed", ImplementTriage{Verdict: TriageFlaky, Tests: []string{"a.TestB"}, Reasoning: "Timing race.", Seed: 42, Issue: "#123"}), true},
		{"flaky with url", coordinator, result("completed", ImplementTriage{Verdict: TriageFlaky, Tests: []string{"a.TestB"}, Reasoning: "Timing race.", Issue: "https://github.com/o/r/issues/9"}), true},
		{"flaky without issue", coordinator, result("completed", ImplementTriage{Verdict: TriageFlaky, Tests: []string{"a.TestB"}, Reasoning: "Timing race."}), false},
		{"unknown verdict", coordinator, result("completed", ImplementTriage{Verdict: "ignore", Tests: []string{"a.TestB"}, Reasoning: "x"}), false},
		{"no tests", coordinator, result("completed", ImplementTriage{Verdict: TriageTestWrong, Reasoning: "x"}), false},
		{"no reasoning", coordinator, result("completed", ImplementTriage{Verdict: TriageTestWrong, Tests: []string{"a.TestB"}}), false},
		{"product without criterion", coordinator, result("completed", ImplementTriage{Verdict: TriageProductWrong, Tests: []string{"a.TestB"}, Reasoning: "x", Behaviour: "y", Location: "z"}), false},
		{"product without location", coordinator, result("completed", ImplementTriage{Verdict: TriageProductWrong, Tests: []string{"a.TestB"}, Reasoning: "x", Behaviour: "y", Criterion: "AC-002"}), false},
		{"incomplete with verdict", coordinator, result("incomplete", product), false},
		{"story worker", Context{SchemaVersion: SchemaVersion, Mode: "implement", WorkflowVersion: 2, Stories: map[string]agent.ContributionStory{"story-001": {Revision: "r1"}}, EngineeringComplete: map[string]bool{"story-001": true}}, result("completed", product), false},
	}
	for _, c := range cases {
		if d := ValidateResult(c.r, c.ctx); d.Valid != c.valid {
			t.Errorf("%s: valid=%v, want %v: %+v", c.name, d.Valid, c.valid, d.Diagnostics)
		}
	}
}
