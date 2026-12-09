package graphexec

import "github.com/cloudvane/litefactory/internal/agent"

// The factory steps of Implement's test-first preparation and of the story
// worker's scope check. Each reads facts and returns an outcome; implement.dot
// decides what follows.
const (
	ImplementTestsDueAction    = "lf_implement_tests_due"
	ImplementTestNeedsAction   = "lf_implement_test_needs"
	ImplementAdoptionAction    = "lf_implement_adoption"
	ImplementTestsSavedAction  = "lf_implement_tests_saved"
	ImplementEnvPrepareAction  = "lf_implement_env_prepare"
	ImplementEngineerDueAction = "lf_implement_engineer_due"
	ImplementScopeAction       = "lf_implement_scope"
)

// ImplementTestsDueSpec declares whether the generation still needs its test
// preparation: due until the environment step recorded built or none.
func ImplementTestsDueSpec() ActionSpec {
	return ActionSpec{Name: ImplementTestsDueAction, Mode: agent.ModeImplement, Outcomes: []string{"due", "done"}}
}

// ImplementTestNeedsSpec declares the step that keeps the test manager's
// completed answer as the generation's environment needs: recorded, or retry
// when the answer was not completed.
func ImplementTestNeedsSpec() ActionSpec {
	return ActionSpec{Name: ImplementTestNeedsAction, Mode: agent.ModeImplement, Outcomes: []string{"recorded", "retry"}}
}

// ImplementAdoptionSpec declares whether the feature checkout still needs the
// one-time setup and adoption task: adopt, or adopted when the state file says so.
func ImplementAdoptionSpec() ActionSpec {
	return ActionSpec{Name: ImplementAdoptionAction, Mode: agent.ModeImplement, Outcomes: []string{"adopt", "adopted"}}
}

// ImplementTestsSavedSpec declares the step that saves the test engineer's
// completed answer: saved when every changed path is a test, state, pipeline or
// .aiteam file, refused when one is product code, blocked when the engineer
// answered blocked.
func ImplementTestsSavedSpec() ActionSpec {
	return ActionSpec{Name: ImplementTestsSavedAction, Mode: agent.ModeImplement, Outcomes: []string{"saved", "refused", "blocked"}}
}

// ImplementEnvPrepareSpec declares the step that builds and health-checks every
// declared test state: built, none when there is no state file or no service,
// repair when a build or health check failed after one rebuild.
func ImplementEnvPrepareSpec() ActionSpec {
	return ActionSpec{Name: ImplementEnvPrepareAction, Mode: agent.ModeImplement, Outcomes: []string{"built", "none", "repair"}}
}

// ImplementEngineerDueSpec declares whether the test engineer still writes the
// generation's planned tests: due until one of its answers was saved.
func ImplementEngineerDueSpec() ActionSpec {
	return ActionSpec{Name: ImplementEngineerDueAction, Mode: agent.ModeImplement, Outcomes: []string{"due", "done"}}
}

// ImplementScopeSpec declares the story worker's scope check: kept, or refused
// when the story branch changed a test or state file.
func ImplementScopeSpec() ActionSpec {
	return ActionSpec{Name: ImplementScopeAction, Mode: agent.ModeImplement, Outcomes: []string{"kept", "refused"}}
}

// ImplementTestPrepSpecs lists the test-first preparation and scope actions.
func ImplementTestPrepSpecs() []ActionSpec {
	return []ActionSpec{
		ImplementTestsDueSpec(), ImplementTestNeedsSpec(), ImplementAdoptionSpec(), ImplementTestsSavedSpec(),
		ImplementEnvPrepareSpec(), ImplementEngineerDueSpec(), ImplementScopeSpec(),
	}
}
