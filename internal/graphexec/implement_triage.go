package graphexec

import "github.com/cloudvane/litefactory/internal/agent"

// The factory steps of Implement's failure triage: the route the test
// manager's verdict takes and the save of the story worker's product fix.
const (
	ImplementTriageAction   = "lf_implement_triage"
	ImplementFixSavedAction = "lf_implement_fix_saved"
)

// ImplementTriageSpec declares the step that reads the test manager's verdict
// on a failing suite: test_wrong, product_wrong or spans_stories as the
// verdict says, quarantined once a flaky verdict quarantined its tests, retry
// when the answer carries no usable verdict.
func ImplementTriageSpec() ActionSpec {
	return ActionSpec{Name: ImplementTriageAction, Mode: agent.ModeImplement, Outcomes: []string{"test_wrong", "product_wrong", "spans_stories", "quarantined", "retry"}}
}

// ImplementFixSavedSpec declares the step that saves the story worker's
// product fix on the feature branch: saved, refused when it changed a test or
// state file or the save failed, blocked when the worker answered blocked.
func ImplementFixSavedSpec() ActionSpec {
	return ActionSpec{Name: ImplementFixSavedAction, Mode: agent.ModeImplement, Outcomes: []string{"saved", "refused", "blocked"}}
}

// ImplementTriageSpecs lists the failure-triage actions.
func ImplementTriageSpecs() []ActionSpec {
	return []ActionSpec{ImplementTriageSpec(), ImplementFixSavedSpec()}
}
