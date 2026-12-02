package graphexec

import (
	"slices"

	"github.com/cloudvane/litefactory/internal/agent"
)

// The steps of the Validate graph that follow the suite. Each does one
// measurable thing and returns an outcome; validate.dot, never Go, decides what
// follows it. The suite step itself is [ValidateSuiteAction].
const (
	ValidateReviewAction  = "lf_validate_review"
	ValidateOutcomeAction = "lf_validate_outcome"
)

// The owner side of the Validate graph. After the outcome the run resolves the
// owner's reply, reports and waits; every remote effect is its own step and is
// reached only from the owner's command.
const (
	ValidateResolveAction = "lf_validate_resolve"
	ValidateReportAction  = "lf_validate_report"
	ValidateAskAction     = "lf_validate_ask"
	ValidatePushAction    = "lf_validate_push"
	ValidateMergeAction   = "lf_validate_merge"
	ValidateCloseAction   = "lf_validate_close"
	// ValidateAnswerAction answers one plain owner comment with one read-only
	// agent. The answer is advice: it records and permits nothing.
	ValidateAnswerAction = "lf_validate_answer"
	// ValidateImplementAction reopens the stories with findings and starts the
	// parent's Implement coordinator on the same feature branch.
	ValidateImplementAction = "lf_validate_implement"
)

// ValidateResolveOutcomes are the outcomes of resolving the owner's reply.
var ValidateResolveOutcomes = []string{"wait", "push", "merge", "close", "stale", "implement", "answer"}

// ValidateEnds are the three ends of the Validate graph, which are also the
// outcomes of the outcome step.
var ValidateEnds = []string{"assessed", "handed_back", "blocked"}

// ValidateControlPolicy is the closed response vocabulary of a Validate agent:
// the reviewer's done or blocked. It never approves.
func ValidateControlPolicy() ControlPolicy {
	return ControlPolicy{Mode: agent.ModeValidate, Responses: []string{"blocked", "done"}}
}

// ValidateReviewSpec declares the step that runs the read-only reviewer on the
// tested commit: done when the reviewer has a recorded answer, retry when it
// still waits for a run slot.
func ValidateReviewSpec() ActionSpec {
	return ActionSpec{Name: ValidateReviewAction, Mode: agent.ModeValidate, Outcomes: []string{"done", "retry"}}
}

// ValidateOutcomeSpec declares the step that records the end of the run from
// the suite and the reviewer's findings.
func ValidateOutcomeSpec() ActionSpec {
	return ActionSpec{Name: ValidateOutcomeAction, Mode: agent.ModeValidate, Outcomes: slices.Clone(ValidateEnds)}
}

// ValidateResolveSpec declares the step that applies the owner's reply. It has
// no remote effect: it records a check or the owner's confirmation, and says
// which step follows.
func ValidateResolveSpec() ActionSpec {
	return ActionSpec{Name: ValidateResolveAction, Mode: agent.ModeValidate, Outcomes: slices.Clone(ValidateResolveOutcomes), Attributes: map[string]AttributeSpec{}}
}

// ValidateReportSpec declares the step that keeps the one report comment current.
func ValidateReportSpec() ActionSpec {
	return ActionSpec{Name: ValidateReportAction, Mode: agent.ModeValidate, Outcomes: []string{"done"}}
}

// ValidateAskSpec declares the step that opens the owner wait. Its lf_source
// names the node an owner reply resumes the run at.
func ValidateAskSpec() ActionSpec {
	return ActionSpec{Name: ValidateAskAction, Mode: agent.ModeValidate, Outcomes: []string{"published"}}
}

// ValidatePushSpec declares the step that pushes the tested commit and finds or
// creates the pull request.
func ValidatePushSpec() ActionSpec {
	return ActionSpec{Name: ValidatePushAction, Mode: agent.ModeValidate, Outcomes: []string{"done"}}
}

// ValidateMergeSpec declares the step that merges the pull request at its head.
func ValidateMergeSpec() ActionSpec {
	return ActionSpec{Name: ValidateMergeAction, Mode: agent.ModeValidate, Outcomes: []string{"done"}}
}

// ValidateCloseSpec declares the step that closes the accepted issues: closed
// when every one is closed, open when something is still open.
func ValidateCloseSpec() ActionSpec {
	return ActionSpec{Name: ValidateCloseAction, Mode: agent.ModeValidate, Outcomes: []string{"closed", "open"}}
}

// ValidateImplementSpec declares the step that hands the findings back to
// Implement: started once the stories are reopened and the coordinator is
// scheduled.
func ValidateImplementSpec() ActionSpec {
	return ActionSpec{Name: ValidateImplementAction, Mode: agent.ModeValidate, Outcomes: []string{"started"}}
}

// ValidateAnswerSpec declares the step that answers a plain owner comment:
// done once the answer is recorded, retry while it waits for a run slot.
func ValidateAnswerSpec() ActionSpec {
	return ActionSpec{Name: ValidateAnswerAction, Mode: agent.ModeValidate, Outcomes: []string{"done", "retry"}}
}

// ValidateSpecs lists every action of the Validate graph, the agent aside.
func ValidateSpecs() []ActionSpec {
	return []ActionSpec{ValidateSuiteSpec(), ValidateReviewSpec(), ValidateOutcomeSpec(),
		ValidateResolveSpec(), ValidateReportSpec(), ValidateAskSpec(), ValidatePushSpec(), ValidateMergeSpec(), ValidateCloseSpec(), ValidateImplementSpec(), ValidateAnswerSpec()}
}
