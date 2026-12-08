package planbrief

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// PlanWhole is the one plan a Plan proposes for a parent: every story with its
// user story, technical approach and acceptance criteria, reviewed and approved
// by the owner once. After approval the factory turns it into stories.
type PlanWhole struct {
	// Revision identifies the exact proposed plan.
	Revision string      `json:"revision"`
	Stories  []PlanDraft `json:"stories"`
	// TestPlan is the plan's parent test-plan section; nil when the plan has none.
	TestPlan *PlanTestPlan `json:"test_plan,omitempty"`
	// Published is the revision whose review was last posted on the parent; only
	// that revision can be approved.
	Published string `json:"published,omitempty"`
	// Approved is the revision the owner approved; empty until then.
	Approved string `json:"approved,omitempty"`
}

// Errors of the one-plan flow.
var (
	ErrPlanWholeLocked   = errors.New("the plan was already approved")
	ErrPlanWholeHasScope = errors.New("this parent already has stories or a promoted story set")
	ErrPlanWholeNoReview = errors.New("no plan is waiting for your approval right now")
)

// PlanWholeRevision derives a plan's revision from its content. A plan without
// a test plan keeps the revision it had before test plans existed.
func PlanWholeRevision(stories []PlanDraft, testPlan *PlanTestPlan) string {
	revs := make([]string, len(stories))
	for i, d := range stories {
		revs[i] = d.Revision()
	}
	if testPlan != nil {
		raw, _ := json.Marshal(testPlan)
		revs = append(revs, "test_plan:"+string(raw))
	}
	return planHash(revs)
}

// PlanWholeKey is the factory key of the story at index i of a plan.
func PlanWholeKey(i int) string { return fmt.Sprintf("story-%03d", i+1) }

// ValidatePlanWhole checks a proposed plan: 1 to MaxPlanStorySetEntries complete
// stories keyed story-001, story-002, … in order, each depending only on
// earlier stories of the same plan.
func ValidatePlanWhole(stories []PlanDraft, scope ContentScope) error {
	if len(stories) == 0 || len(stories) > MaxPlanStorySetEntries {
		return fmt.Errorf("a plan has 1 to %d stories, not %d", MaxPlanStorySetEntries, len(stories))
	}
	var faults []error
	for i, d := range stories {
		if d.Key != PlanWholeKey(i) {
			faults = append(faults, fmt.Errorf("story %d must have key %s", i+1, PlanWholeKey(i)))
		}
		for _, dep := range d.Dependencies.StoryKeys {
			if !slices.ContainsFunc(stories[:i], func(e PlanDraft) bool { return e.Key == dep }) {
				faults = append(faults, fmt.Errorf("%s may depend only on earlier stories of this plan, not %s", PlanWholeKey(i), dep))
			}
		}
		if len(d.Questions) > 0 {
			faults = append(faults, fmt.Errorf("%s carries open questions: ask them in result.questions instead", PlanWholeKey(i)))
		}
		if err := d.Validate("acceptance", scope); err != nil {
			faults = append(faults, fmt.Errorf("%s: %w", PlanWholeKey(i), err))
		}
	}
	return errors.Join(faults...)
}

// WholeOpen reports that this parent plans through one plan: it has no stories
// and no promoted story set. A proposed, unpromoted set is replaced by the plan.
func (s *PlanState) WholeOpen() bool {
	return len(s.Stories) == 0 && (s.StorySet == nil || !s.StorySet.Promoted) && (s.Whole == nil || s.Whole.Approved == "")
}

// ProposeWhole records a proposed plan. A changed plan gets a new revision and
// needs a new approval; the same plan again changes nothing.
func (s *PlanState) ProposeWhole(stories []PlanDraft, testPlan *PlanTestPlan) (revision string, changed bool, err error) {
	if s.Whole != nil && s.Whole.Approved != "" {
		return "", false, ErrPlanWholeLocked
	}
	if !s.WholeOpen() {
		return "", false, ErrPlanWholeHasScope
	}
	revision = PlanWholeRevision(stories, testPlan)
	if s.Whole != nil && s.Whole.Revision == revision {
		return revision, false, nil
	}
	s.Whole = &PlanWhole{Revision: revision, Stories: slices.Clone(stories), TestPlan: testPlan}
	s.StorySet = nil
	return revision, true, nil
}

// MarkWholePublished records that the review of revision was posted.
func (s *PlanState) MarkWholePublished(revision string) bool {
	if s.Whole == nil || s.Whole.Revision != revision || s.Whole.Approved != "" || s.Whole.Published == revision {
		return false
	}
	s.Whole.Published = revision
	return true
}

// ApproveWhole applies the owner's approval to the plan whose review is posted.
func (s *PlanState) ApproveWhole(replyID int64) error {
	if s.Whole == nil || s.Whole.Published == "" || s.Whole.Published != s.Whole.Revision {
		return ErrPlanWholeNoReview
	}
	if slices.Contains(s.ConsumedReplies, replyID) || s.Whole.Approved == s.Whole.Revision {
		return nil
	}
	s.Whole.Approved = s.Whole.Revision
	s.ConsumedReplies = append(s.ConsumedReplies, replyID)
	return nil
}

// WholeOwed reports the approved plan's stories that have no story state yet.
func (s *PlanState) WholeOwed() []PlanDraft {
	if s.Whole == nil || s.Whole.Approved == "" {
		return nil
	}
	var owed []PlanDraft
	for _, d := range s.Whole.Stories {
		if _, err := s.story(d.Key); err != nil {
			owed = append(owed, d)
		}
	}
	return owed
}

// SettleWhole records the owner's one approval on every story of the approved
// plan, for all three stages, and approves the assembled plan. It runs once
// every story exists; it reports whether anything changed.
func (s *PlanState) SettleWhole() (bool, error) {
	if s.Whole == nil || s.Whole.Approved == "" || len(s.WholeOwed()) > 0 {
		return false, nil
	}
	if s.AssembledApproval != "" && s.AssembledApproval == s.PlanSetRevision() {
		return false, nil
	}
	for _, d := range s.Whole.Stories {
		item, err := s.story(d.Key)
		if err != nil {
			return false, err
		}
		for _, stage := range planStages {
			ref, err := s.ReviewRevision(d.Key, stage)
			if err != nil {
				return false, err
			}
			approve(item, stage, ref, ApprovalByOwner)
		}
		item.Wait = nil
	}
	s.AssembledApproval = s.PlanSetRevision()
	s.AssembledWait = ""
	return true, nil
}

// wholeUnsettled reports an approved whole plan whose stories are not all
// created and approved yet.
func (s *PlanState) wholeUnsettled() bool {
	return s.Whole != nil && s.Whole.Approved != "" && s.AssembledApproval == ""
}
