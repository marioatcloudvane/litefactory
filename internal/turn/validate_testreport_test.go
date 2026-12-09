package turn

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cloudvane/litefactory/internal/planbrief"
)

// The (Auto) criteria of a published story come from its hidden plan content;
// a body without it falls back to the visible, entity-escaped lines.
func TestAutoCriteria(t *testing.T) {
	draft := planbrief.PlanDraft{
		Criteria: []planbrief.PlanCriterion{
			{ID: "AC-001", Text: "export runs", ProofMethod: "(Auto) e2e test"},
			{ID: "AC-002", Text: "looks right", ProofMethod: "(Manual) owner check"},
			{ID: "AC-003", Text: "file readable", ProofMethod: " (Auto) integration"},
		},
		Tests: []planbrief.PlanTestEntry{
			{ID: "TP-001", Covers: []string{"AC-001"}},
			{ID: "TP-002", Covers: []string{"AC-001", "AC-002"}},
		},
	}
	raw, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	body := "# Userstory\n\n- [ ] AC-001: export runs\n\n<!-- lf:plan-content v=1 data=" + string(raw) + " -->\n"
	want := []storyAutoCriterion{{ID: "AC-001", TPIDs: []string{"TP-001", "TP-002"}}, {ID: "AC-003"}}
	if got := autoCriteria(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("plan content: got %#v, want %#v", got, want)
	}

	visible := "## Acceptance Criteria\n\n- [ ] AC-001: export runs &#40;Auto&#41;\n- [ ] AC-002: looks right (Manual)\n\n# Test plan\n\n- TP&#45;001 · e2e · state s · proves: p · covers AC&#45;001\n- TP-002 · e2e · state s · proves: p · covers AC-002, AC-001\n"
	want = []storyAutoCriterion{{ID: "AC-001", TPIDs: []string{"TP-001", "TP-002"}}}
	if got := autoCriteria(visible); !reflect.DeepEqual(got, want) {
		t.Fatalf("visible lines: got %#v, want %#v", got, want)
	}
}

func TestTestProved(t *testing.T) {
	green := map[string]bool{"pkg.TestExport_TP_001": true, "pkg.TestOther_TP_0021": true}
	if !testProved([]string{"TP-001"}, green) {
		t.Fatal("a passing test carrying the token proves the criterion")
	}
	if testProved([]string{"TP-002"}, green) || testProved(nil, green) {
		t.Fatal("a longer number or no entry proves nothing")
	}
}
