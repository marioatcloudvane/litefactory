package standards

import "slices"

// ValidateReviewerRole is the one Validate reviewer. It took over the work of
// the retired Validate reviewer roles, so it reads their standards too.
const ValidateReviewerRole = "validate-reviewer"

// retiredRoles maps a role to the retired role names whose standards it
// inherited. A standard keeps its applies_to as published.
var retiredRoles = map[string][]string{
	ValidateReviewerRole: {"validate-architecture", "validate-acceptance", "validate-code"},
}

// AppliesToRole says a standard with these applies_to roles reaches role,
// directly or through a retired role the role took over.
func AppliesToRole(appliesTo []string, role string) bool {
	if slices.Contains(appliesTo, role) {
		return true
	}
	for _, old := range retiredRoles[role] {
		if slices.Contains(appliesTo, old) {
			return true
		}
	}
	return false
}
