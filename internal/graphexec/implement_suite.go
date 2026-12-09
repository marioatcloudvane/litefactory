package graphexec

import "github.com/cloudvane/litefactory/internal/agent"

// The factory actions of an Implement job that run the tests: the full suite
// after every story merge, the merge gate it closes, the regression report,
// and a story's own planned tests on the worker path.
const (
	ImplementMergeGateAction  = "lf_implement_merge_gate"
	ImplementSuiteAction      = "lf_implement_suite"
	ImplementRegressionAction = "lf_implement_regression"
	ImplementStoryTestsAction = "lf_implement_story_tests"
)

// ImplementMergeGateSpec declares the decision before every merge: open when
// the latest suite of the generation was clean or none ran yet, stopped when
// it found a regression on the current feature head, recheck when it found a
// regression and the feature head has moved since.
func ImplementMergeGateSpec() ActionSpec {
	return ActionSpec{Name: ImplementMergeGateAction, Mode: agent.ModeImplement, Outcomes: []string{"open", "stopped", "recheck"}}
}

// ImplementSuiteSpec declares the full suite on the feature head: clean,
// regression when a test that was green is no longer green or the suite
// cannot run, flaky when it is clean but a test failed and passed on the
// rerun and is not quarantined yet, retry when another suite holds the lock.
func ImplementSuiteSpec() ActionSpec {
	return ActionSpec{Name: ImplementSuiteAction, Mode: agent.ModeImplement, Outcomes: []string{"clean", "regression", "flaky", "retry"}}
}

// ImplementRegressionSpec declares the regression report on the parent.
func ImplementRegressionSpec() ActionSpec {
	return ActionSpec{Name: ImplementRegressionAction, Mode: agent.ModeImplement, Outcomes: []string{"published"}}
}

// ImplementStoryTestsSpec declares the run of a story's planned tests in its
// worker's worktree: green, red, or none when no test carries the story's
// test-plan ids.
func ImplementStoryTestsSpec() ActionSpec {
	return ActionSpec{Name: ImplementStoryTestsAction, Mode: agent.ModeImplement, Outcomes: []string{"green", "red", "none"}}
}

// ImplementSuiteSpecs lists the test actions of the Implement graph.
func ImplementSuiteSpecs() []ActionSpec {
	return []ActionSpec{ImplementMergeGateSpec(), ImplementSuiteSpec(), ImplementRegressionSpec(), ImplementStoryTestsSpec()}
}
