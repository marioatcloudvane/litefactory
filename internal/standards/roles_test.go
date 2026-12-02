package standards

import "testing"

// The one Validate reviewer reads the standards of the retired reviewer roles.
func TestAppliesToRoleMapsRetiredValidateRoles(t *testing.T) {
	for _, old := range []string{"validate-architecture", "validate-acceptance", "validate-code", "validate-reviewer"} {
		if !AppliesToRole([]string{old}, ValidateReviewerRole) {
			t.Errorf("%s does not reach the reviewer", old)
		}
	}
	if AppliesToRole([]string{"validate-architecture"}, "story-worker") || AppliesToRole([]string{"story-worker"}, ValidateReviewerRole) {
		t.Error("mapping leaked to another role")
	}
	snap := Snapshot{Standards: []Standard{{ID: "a", AppliesTo: []string{"validate-architecture"}}, {ID: "b", AppliesTo: []string{"plan-technical"}}}}
	if got := filterStandards(snap, ValidateReviewerRole, nil); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("filtered %+v", got)
	}
}
