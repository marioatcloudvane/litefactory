package planbrief

import (
	"slices"
	"strings"
	"testing"
)

// The tracker body is the truth: owner edits never block the tick-off, and a
// criterion the body no longer lists is reported, not an error.
func TestProjectTypedAcceptanceTicksWhatTheTrackerLists(t *testing.T) {
	base := "## Acceptance Criteria\n\n- [ ] AC-001: String must be x\nEvidence contract: explanation only\n\n## Tasks\nOriginal task\n"
	for _, tc := range []struct {
		name, live, want string
		missing          []string
	}{
		{"preserves narrative", base, strings.Replace(base, "[ ]", "[x]", 1), nil},
		{"preserves unrelated edits", strings.Replace(base, "Original task", "Owner note", 1), strings.Replace(strings.Replace(base, "Original task", "Owner note", 1), "[ ]", "[x]", 1), nil},
		{"idempotent checkbox", strings.Replace(base, "[ ]", "[x]", 1), strings.Replace(base, "[ ]", "[x]", 1), nil},
		{"owner changed requirement text", strings.Replace(base, "must be x", "must be y", 1), strings.Replace(strings.Replace(base, "must be x", "must be y", 1), "[ ]", "[x]", 1), nil},
		{"owner added a criterion", strings.Replace(base, "Evidence contract:", "- [ ] AC-002: new\nEvidence contract:", 1), strings.Replace(strings.Replace(base, "Evidence contract:", "- [ ] AC-002: new\nEvidence contract:", 1), "[ ] AC-001", "[x] AC-001", 1), nil},
		{"owner removed the criterion", strings.Replace(base, "- [ ] AC-001: String must be x\n", "", 1), strings.Replace(base, "- [ ] AC-001: String must be x\n", "", 1), []string{"AC-001"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, missing := ProjectTypedAcceptance(tc.live, map[string]bool{"AC-001": true})
			if got != tc.want || !slices.Equal(missing, tc.missing) {
				t.Fatalf("got %q missing %v", got, missing)
			}
		})
	}
}

// Graph Plan renders the section under its level-1 PlanAcceptanceHeading and
// follows it with level-1 and level-2 architecture headings (#385's stories).
func TestProjectTypedAcceptanceGraphPlanLayout(t *testing.T) {
	frozen := "## Scope\n\n- [ ] not a criterion\n\n" + PlanAcceptanceHeading + "\n\n- [ ] AC-001: Bug is a distinct workflow&#46;\n- [ ] AC-002: Admission is stored&#46;\n\n# Architecture\n\n## Architecture - General\n\n- [ ] AC-003: architecture text, not a criterion\n"
	got, missing := ProjectTypedAcceptance(frozen, map[string]bool{"AC-001": true, "AC-002": false, "AC-003": true})
	want := strings.Replace(frozen, "- [ ] AC-001:", "- [x] AC-001:", 1)
	if got != want || !slices.Equal(missing, []string{"AC-003"}) {
		t.Fatalf("graph Plan projection changed other content:\n%s\nmissing %v", got, missing)
	}
}
