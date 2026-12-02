package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
)

// ValidateWorkflowPolicy supplies Validate's response words, result decoder and
// comment contract to the shared graph mechanisms. It carries no flow: order
// and branches are declared in validate.dot.
func ValidateWorkflowPolicy() WorkflowPolicy {
	return WorkflowPolicy{
		Mode:          agent.ModeValidate,
		Control:       graphexec.ValidateControlPolicy(),
		Specs:         graphexec.ValidateSpecs(),
		Decode:        agentresult.DecodeValidateNode,
		Respond:       validateRespond,
		Contract:      validateWorkflowComment,
		Render:        renderValidateComment,
		NextStep:      func(*graphexec.Profile, string, string) string { return "" },
		ResultPerNode: true,
	}
}

// ValidateFlowSpecs is the closed registry the packaged Validate graph is
// captured against: the shared actions and the Validate actions.
func ValidateFlowSpecs() (graphexec.Registry, error) {
	return WorkflowSpecs(ValidateWorkflowPolicy())
}

// validateRespond maps the reviewer's retained result to its response: done
// for a finished review and blocked otherwise.
func validateRespond(r agentresult.Result) (string, error) {
	switch r.Outcome {
	case "completed":
		return agentresult.ValidateResponseDone, nil
	case "incomplete", "blocked":
		return "blocked", nil
	}
	return "", fmt.Errorf("outcome %q is not completed, incomplete or blocked", r.Outcome)
}

// ValidateStory is one frozen story under review: its key, the approved
// revision and its acceptance criteria.
type ValidateStory struct {
	Key      string
	Title    string
	Revision string
	Criteria []string
	// ExecutionRequired are the criteria whose frozen text needs an executed
	// passing check; a (Manual) criterion may be judged by reading.
	ExecutionRequired []string
	// Text is the approved story revision itself: its criteria and plan.
	Text string
	// OwnerGuidance is the owner's decision recorded on the story's Implement
	// ledger row when it was resumed, or empty. It amends how the frozen
	// criteria are judged; it never changes Text, Revision or Criteria.
	OwnerGuidance string `json:"owner_guidance,omitempty"`
	// OwnerQuestion is the worker's question OwnerGuidance answered, kept on
	// the ledger row at resume. It is set only together with OwnerGuidance.
	OwnerQuestion string `json:"owner_question,omitempty"`
	// Deviations are the decisions the story's worker made where the plan was
	// silent, kept on its Implement ledger row from the accepted completed
	// answer: what was chosen, why, file:line. Reviewers judge them; they never
	// change Text, Revision or Criteria.
	Deviations []string `json:"deviations,omitempty"`
}

// ValidateFlowBindings supplies the trusted run context the Validate steps need.
// Every value comes from factory state, never from agent text.
type ValidateFlowBindings struct {
	Profile *graphexec.Profile
	// Stories lists the frozen stories under review.
	Stories func(ctx context.Context, opts Options, req ActivityRequest) ([]ValidateStory, error)
	// Repo opens a read-only scratch checkout detached at the tested commit.
	Repo ValidateSuiteRepo
	// Reviewers starts the reviewer; Slots meters the run-slot pool.
	Reviewers ValidateReviewRunner
	Slots     ValidateSlots
	// Answers starts the read-only agent that answers a plain owner comment.
	Answers ValidateAnswerRunner
	// Delivery supplies the trusted context of the owner steps: the forge, the
	// delivery target, the branch head, the guarded push and the owner identity.
	Delivery ValidateDelivery
	// AdvanceStory moves a story branch on the remote forward to the tested
	// commit, fast-forward only. It returns false, changing nothing, when the
	// branch is missing or cannot be fast-forwarded to the commit.
	AdvanceStory func(ctx context.Context, branch, commit string) (bool, error)
	Now          func() time.Time
}

func (b ValidateFlowBindings) now(opts Options) time.Time {
	if b.Now != nil {
		return b.Now().UTC()
	}
	return graphNow(opts)
}

// RegisterValidateFlow registers the Validate steps after the suite in both registries.
func RegisterValidateFlow(specs *graphexec.Registry, activities *ActivityRegistry, b ValidateFlowBindings) error {
	if specs == nil || activities == nil || b.Profile == nil {
		return errors.New("validate flow requires registries and a profile")
	}
	for name, handler := range map[string]ActivityHandler{
		graphexec.ValidateReviewAction:    ValidateReviewActivity{b: b},
		graphexec.ValidateOutcomeAction:   ValidateOutcomeActivity{b},
		graphexec.ValidateResolveAction:   ValidateResolveActivity{b},
		graphexec.ValidateReportAction:    ValidateReportActivity{b},
		graphexec.ValidateAskAction:       ValidateAskActivity{b},
		graphexec.DeliverAction:           DeliveryActivity{validate: &b},
		graphexec.ValidatePushAction:      ValidatePushActivity{b},
		graphexec.ValidateMergeAction:     ValidateMergeActivity{b},
		graphexec.ValidateCloseAction:     ValidateCloseActivity{b},
		graphexec.ValidateImplementAction: ValidateImplementActivity{b},
		graphexec.ValidateAnswerAction:    ValidateAnswerActivity{b},
	} {
		if err := activities.Register(name, handler); err != nil {
			return err
		}
	}
	for _, spec := range []graphexec.ActionSpec{graphexec.DeliverSpec(agent.ModeValidate), graphexec.ValidateReviewSpec(), graphexec.ValidateOutcomeSpec(),
		graphexec.ValidateResolveSpec(), graphexec.ValidateReportSpec(), graphexec.ValidateAskSpec(), graphexec.ValidatePushSpec(), graphexec.ValidateMergeSpec(), graphexec.ValidateCloseSpec(), graphexec.ValidateImplementSpec(), graphexec.ValidateAnswerSpec()} {
		if _, ok := specs.Resolve(spec.Name); ok {
			continue
		}
		if err := specs.Register(spec); err != nil {
			return err
		}
	}
	return nil
}

// validateStep is the verified binding shared by the Validate steps: the pinned
// profile node and this reserved attempt.
type validateStep struct {
	node    graphexec.Node
	attempt store.GraphNodeAttempt
	profile *graphexec.Profile
}

func loadValidateStep(ctx context.Context, opts Options, req ActivityRequest, profile *graphexec.Profile, action string) (validateStep, error) {
	var step validateStep
	if opts.DB == nil || profile == nil || req.Mode != agent.ModeValidate {
		return step, errors.New("validate step requires admitted Validate context")
	}
	instance, err := opts.DB.GetGraphInstance(ctx, req.InstanceID)
	if err != nil {
		return step, err
	}
	pin, err := opts.DB.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return step, err
	}
	node, ok := profile.Node(req.Node)
	if !ok || graphexec.ValidateDeliveryAction(node) != action || pin.Digest != profile.Digest || pin.Mode != string(agent.ModeValidate) {
		return step, errors.New("validate step profile binding mismatch")
	}
	attempt, err := opts.DB.GetGraphNodeAttempt(ctx, req.NodeAttemptID)
	if err != nil {
		return step, err
	}
	if attempt.InstanceID != instance.ID || attempt.Node != req.Node || attempt.Status != store.GraphRunning || instance.CurrentNode != req.Node {
		return step, errors.New("validate step attempt binding mismatch")
	}
	return validateStep{node: node, attempt: attempt, profile: profile}, nil
}

// validateSuiteView is the retained suite result a step reads.
type validateSuiteView struct {
	Attempt store.GraphNodeAttempt
	Output  validateSuiteOutput
	Tree    string
}

// latestValidateSuite reads the newest finished result of the named suite node.
// A result that is still retry has no commit verdict yet and is skipped.
func latestValidateSuite(ctx context.Context, opts Options, instanceID int64, node string) (validateSuiteView, error) {
	attempts, err := opts.DB.ListGraphNodeAttempts(ctx, instanceID)
	if err != nil {
		return validateSuiteView{}, err
	}
	for i := len(attempts) - 1; i >= 0; i-- {
		a := attempts[i]
		if a.Node != node || a.Status != store.GraphSucceeded || a.Outcome == "retry" {
			continue
		}
		outputs, err := opts.DB.ListGraphOutputsBoundedByReference(ctx, a.ID, validateSuiteOutputMaxBytes, 16, "assessment", "assessment_id")
		if err != nil {
			return validateSuiteView{}, err
		}
		for _, o := range outputs {
			if o.Kind != store.GraphOutputJSON {
				continue
			}
			var out validateSuiteOutput
			if err := json.Unmarshal(o.Payload, &out); err != nil {
				return validateSuiteView{}, fmt.Errorf("retained suite result is unreadable: %w", err)
			}
			if !isFullSHA(out.Commit) || out.Outcome != a.Outcome {
				return validateSuiteView{}, errors.New("retained suite result has no usable commit or outcome")
			}
			if out.RunID > 0 {
				run, e := opts.DB.GetSuiteRun(ctx, out.RunID)
				if e != nil {
					return validateSuiteView{}, e
				}
				if run.InstanceID != instanceID || run.Commit != out.Commit {
					return validateSuiteView{}, errors.New("suite result belongs to another instance or commit")
				}
			}
			return validateSuiteView{Attempt: a, Output: out, Tree: out.TreeAfter}, nil
		}
	}
	return validateSuiteView{}, errors.New("no suite result has been retained yet")
}
