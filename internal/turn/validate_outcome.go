package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
)

// ValidateJoinedStory is the reviewer's assessment of one story. When the
// reviewer has no usable result its findings are unverified, never satisfied,
// and the reviewer role is listed under Unresolved.
type ValidateJoinedStory struct {
	Story      string                      `json:"story"`
	SnapshotID string                      `json:"snapshot_id"`
	Criteria   []agent.ContributionFinding `json:"criteria"`
	Reviews    []agent.ContributionFinding `json:"reviews"`
	Unresolved []string                    `json:"unresolved,omitempty"`
}

// ValidateHandback is the failing suite of the tested commit, as Implement
// gets it. Every field is taken from a retained record; nothing is invented.
type ValidateHandback struct {
	Commit      string            `json:"commit"`
	SuiteRecord string            `json:"suite_record"`
	Failures    []HandbackFailure `json:"failures"`
}

// HandbackFailure is one failing suite command with the output that showed it.
type HandbackFailure struct {
	Command     string   `json:"command"`
	Argv        []string `json:"argv"`
	Exit        *int     `json:"exit,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	OutputTail  string   `json:"output_tail,omitempty"`
	SuiteRecord string   `json:"suite_record"`
}

// ValidateOutcomeActivity joins the reviewer's findings per story and records
// the end of the run. It runs no agent and has no remote effect. It returns:
//
//	assessed     the suite passed
//	handed_back  the suite failed: Implement must change something
//	blocked      the suite could not give a trustworthy answer
//
// It never says accepted or approved: an assessment is a finding with evidence.
type ValidateOutcomeActivity struct{ b ValidateFlowBindings }

// Execute records one outcome per run and tested commit.
func (h ValidateOutcomeActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	step, err := loadValidateStep(ctx, opts, req, h.b.Profile, graphexec.ValidateOutcomeAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	suite, err := latestValidateSuite(ctx, opts, req.InstanceID, step.node.Attrs["lf_suite"])
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	commit := suite.Output.Commit
	// A recorded outcome never changes: running again returns it.
	if prior, err := opts.DB.GetValidateOutcome(ctx, req.InstanceID, commit); err == nil {
		return validateOutcomeResult(prior)
	} else if !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}
	reviews, err := opts.DB.ListValidateReviews(ctx, req.InstanceID, commit)
	if err != nil {
		return ActivityResult{}, err
	}
	var stories []ValidateStory
	if h.b.Stories != nil {
		if stories, err = h.b.Stories(ctx, opts, req); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, fmt.Errorf("read the stories under review: %w", err)
		}
	}
	joined := JoinValidateAssessments(stories, validateSnapshotID(commit), reviews)
	end, reason := decideValidateEnd(suite.Output)
	out := store.ValidateOutcome{InstanceID: req.InstanceID, Commit: commit, Outcome: end, Reason: clipText(reason, 500), CreatedAt: h.b.now(opts)}
	if out.Assessment, err = json.Marshal(joined); err != nil {
		return ActivityResult{}, err
	}
	if end == store.ValidateHandedBack {
		handback := ValidateHandback{Commit: commit, Failures: []HandbackFailure{}}
		if suite.Output.RunID != 0 {
			handback.SuiteRecord = fmt.Sprintf("suite run %d", suite.Output.RunID)
			if handback.Failures, err = suiteFailures(ctx, opts.DB, suite.Output.RunID); err != nil {
				return ActivityResult{Diagnostic: err.Error()}, err
			}
		}
		if len(handback.Failures) == 0 {
			handback.Failures = []HandbackFailure{{Command: "full suite", Reason: firstNonBlank(suite.Output.Reason, "the suite failed"), SuiteRecord: handback.SuiteRecord}}
		}
		if out.Handback, err = json.Marshal(handback); err != nil {
			return ActivityResult{}, err
		}
	}
	recorded, err := opts.DB.PutValidateOutcome(ctx, out)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	return validateOutcomeResult(recorded)
}

func validateOutcomeResult(o store.ValidateOutcome) (ActivityResult, error) {
	return validateJSONResult(o.Outcome, map[string]any{"commit": o.Commit, "outcome": o.Outcome, "reason": o.Reason, "outcome_id": o.ID})
}

// decideValidateEnd derives the end from the suite result alone.
func decideValidateEnd(suite validateSuiteOutput) (end, reason string) {
	switch suite.Outcome {
	case store.SuitePassed:
		return store.ValidateAssessed, ""
	case store.SuiteFailed:
		return store.ValidateHandedBack, firstNonBlank(suite.Reason, "the suite failed")
	}
	return store.ValidateBlocked, firstNonBlank(suite.Reason, "the suite could not give a trustworthy answer")
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// JoinValidateAssessments takes the reviewer's recorded findings per story: every
// criterion and the code review. When the reviewer has no usable result for a
// story, its items are unverified and the story lists the reviewer as unresolved.
func JoinValidateAssessments(stories []ValidateStory, snapshot string, reviews []store.ValidateReview) []ValidateJoinedStory {
	state, reason := "", "no usable result was recorded"
	perStory := map[string]agentresult.AssessmentStory{}
	for _, r := range reviews {
		if r.Role != agent.ReviewRoleReviewer {
			continue
		}
		state, reason = r.State, firstNonBlank(r.Reason, reason)
		if r.State == store.ReviewAccepted {
			var found []agentresult.AssessmentStory
			if err := json.Unmarshal(r.Findings, &found); err != nil {
				state, reason = store.ReviewMalformed, "the stored findings are unreadable"
			}
			for _, s := range found {
				perStory[s.Story] = s
			}
		}
	}
	unresolved := func(name, class string) agent.ContributionFinding {
		return agent.ContributionFinding{Name: name, Status: "unverified", Classification: class, Evidence: []agent.EvidenceExplanation{{Summary: "Not reviewed: the reviewer has no usable result (" + clipText(reason, 200) + ").", CheckIDs: []string{}}}}
	}
	out := make([]ValidateJoinedStory, 0, len(stories))
	for _, s := range stories {
		j := ValidateJoinedStory{Story: s.Key, SnapshotID: snapshot, Criteria: []agent.ContributionFinding{}, Reviews: []agent.ContributionFinding{}}
		found, ok := perStory[s.Key]
		ok = ok && state == store.ReviewAccepted
		pick := func(group []agent.ContributionFinding, name, class string) agent.ContributionFinding {
			if ok {
				for _, f := range group {
					if f.Name == name {
						return f
					}
				}
			}
			return unresolved(name, class)
		}
		for _, c := range s.Criteria {
			j.Criteria = append(j.Criteria, pick(found.Criteria, c, "blocking"))
		}
		j.Reviews = append(j.Reviews, pick(found.Reviews, "code", "advisory"))
		if !ok {
			j.Unresolved = []string{agent.ReviewRoleReviewer}
		}
		out = append(out, j)
	}
	return out
}
