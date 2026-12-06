package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudvane/litefactory/internal/commandtext"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// planWholeStage proposes one whole plan for the parent: every story with its
// user story, technical approach and acceptance criteria, approved once.
const planWholeStage = graphexec.PlanWholeCondition

// PlanApproveCommand approves the whole plan whose review is posted.
const PlanApproveCommand = "/approve"

// planParentStage reports a stage that works on the whole parent, not a story.
func planParentStage(stage string) bool {
	return stage == planSetStage || stage == planWholeStage
}

// isPlanApprove reports a bare `/approve` on the first line.
func isPlanApprove(body string) bool {
	line, _ := planbrief.PlanCommandLine(body)
	return strings.TrimSpace(commandtext.Normalize(line)) == PlanApproveCommand
}

// planWholeBinding is the factory's account of the plan stage in the prompt.
func planWholeBinding(s planbrief.PlanState) string {
	text := "\nFactory-selected stage: plan; whole-parent scope; result branch: result.payload.plan.storyplan. Return every story complete (user story, scope, architecture, criteria, tasks) keyed story-001, story-002, … in order. The factory publishes the plan on the parent; the owner approves it once with `/approve`, and only then does the factory create the stories.\n"
	if s.Whole != nil && s.Whole.Approved == "" {
		text += fmt.Sprintf("A plan with revision %s is already proposed and not approved. Revise it from the owner's words; a changed plan gets a new revision and a new review.\n", s.Whole.Revision)
	}
	return text
}

// wholeEffect records a proposed plan in saved state and nothing else: it
// creates no issue and approves nothing.
func (r *planGraphRuntime) wholeEffect(ctx context.Context, a ActivityRequest, node planRetained) (ActivityResult, error) {
	if r.stage != planWholeStage {
		return r.setReceipt(a, "", "failed", fmt.Sprintf("a whole plan is proposed only at the plan stage, but the factory selected the %q stage", r.stage))
	}
	revision, detail := "", "the same plan was already recorded; nothing changed"
	err := r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		if s.SharedRevision == "" {
			s.SharedRevision = "initial"
		}
		rev, changed, e := s.ProposeWhole(node.Whole.Stories)
		revision = rev
		if changed {
			detail = "the plan was recorded"
		}
		return changed, e
	})
	switch {
	case errors.Is(err, planbrief.ErrPlanWholeLocked), errors.Is(err, planbrief.ErrPlanWholeHasScope):
		return r.setReceipt(a, "", "conflict", err.Error())
	case err != nil:
		return ActivityResult{}, fmt.Errorf("record plan: %w", err)
	}
	return r.setReceipt(a, revision, "applied", detail)
}

// wholeReviewText appends the saved plan and the approval command to the
// agent's comment, and records that this revision's review is posted. A plan a
// later proposal replaced is never published for review.
func (r *planGraphRuntime) wholeReviewText(ctx context.Context, node planRetained, comment string) (string, error) {
	if node.Whole == nil {
		return "", errors.New("plan review has no proposed plan in the retained result")
	}
	revision := planbrief.PlanWholeRevision(node.Whole.Stories)
	var stories []planbrief.PlanDraft
	err := r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		if s.Whole == nil || s.Whole.Revision != revision || s.Whole.Approved != "" {
			return false, errors.New("the proposed plan is no longer the current unapproved plan, so it is not published for review")
		}
		stories = s.Whole.Stories
		return s.MarkWholePublished(revision), nil
	})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if comment != "" {
		b.WriteString(comment + "\n\n")
	}
	for i, d := range stories {
		b.WriteString(renderWholeStory(i, d))
	}
	tail := "\nTo approve this plan, reply `/approve`. To change it, reply with what to change; a changed plan is posted again and needs a new `/approve`. After approval the factory creates one sub-issue per story for Implement.\n"
	text := b.String()
	if limit := github.CommentSizeLimit - len(tail) - 200; len(text) > limit {
		text = text[:limit] + "\n\n_(The plan is too long for one comment and was shortened here.)_\n"
	}
	return text + tail, nil
}

// renderWholeStory is one story section of the plan review.
func renderWholeStory(i int, d planbrief.PlanDraft) string {
	var b strings.Builder
	line := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	fmt.Fprintf(&b, "### %d. %s (`%s`)\n\n", i+1, line(d.Name), d.Key)
	fmt.Fprintf(&b, "**User story:** As %s, I want %s, so that %s.\n\n", line(d.UserStory.Actor), line(d.UserStory.Want), line(d.UserStory.Benefit))
	if len(d.Dependencies.StoryKeys) > 0 {
		fmt.Fprintf(&b, "**Depends on:** %s\n\n", strings.Join(d.Dependencies.StoryKeys, ", "))
	}
	fmt.Fprintf(&b, "**In scope:** %s\n\n", line(strings.Join(d.InScope, "; ")))
	if len(d.NotInScope) > 0 {
		fmt.Fprintf(&b, "**Not in scope:** %s\n\n", line(strings.Join(d.NotInScope, "; ")))
	}
	if d.Architecture != nil {
		b.WriteString("**Technical approach:**\n")
		for _, g := range d.Architecture.General {
			fmt.Fprintf(&b, "- %s: %s\n", line(g.Area), line(g.Decision))
		}
		b.WriteString("\n")
	}
	b.WriteString("**Acceptance criteria:**\n")
	for _, c := range d.Criteria {
		fmt.Fprintf(&b, "- %s %s\n", c.ID, line(c.Text))
	}
	fmt.Fprintf(&b, "\n%d tasks.\n\n", len(d.Tasks))
	return b.String()
}

// approveWhole applies the owner's bare `/approve` written on the parent.
func (r *planGraphRuntime) approveWhole(ctx context.Context) error {
	trigger := r.req.Trigger
	if trigger.AuthorID < 1 || trigger.AuthorID != r.ownerID {
		return &planSetRefusal{reason: "Plan not approved: only the authenticated owner can approve the plan."}
	}
	err := r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		before := len(s.ConsumedReplies)
		if e := s.ApproveWhole(trigger.CommentID); e != nil {
			return false, e
		}
		return len(s.ConsumedReplies) != before, nil
	})
	if errors.Is(err, planbrief.ErrPlanWholeNoReview) {
		return &planSetRefusal{reason: "Plan not approved: " + err.Error() + ". The next plan review says when `/approve` applies."}
	}
	return err
}

// materializeWhole turns the approved plan into stories: one sub-issue per
// story, created by the factory from the approved text, then the owner's one
// approval recorded on every story so the plan is saved for Implement. It is
// safe to repeat: a story created before is found by its request and kept.
func (r *planGraphRuntime) materializeWhole(ctx context.Context) error {
	if r.story != "" {
		return nil
	}
	s, _, err := r.state(ctx)
	if err != nil || s.Whole == nil || s.Whole.Approved == "" {
		return err
	}
	owed := s.WholeOwed()
	if len(owed) > 0 {
		forge, err := r.storyForge()
		if err != nil {
			return err
		}
		h := PlanStoryActivity{DB: r.opts.DB, Forge: forge, Redactor: r.opts.MCP.Redactor, LockDir: r.opts.MCP.Paths.StoryProgressLocksDir()}
		candidate := "plan-whole-" + s.Whole.Approved[:16]
		for _, d := range owed {
			request := graphexec.PlanStoryRequest{RequestID: candidate + "-" + d.Key, Operation: "create", Stage: "acceptance", Candidate: candidate, Upstream: []string{}, SharedRevision: s.SharedRevision, Draft: d, Approved: true}
			authority := PlanStoryAuthority{Parent: r.parentRef.String(), Repo: github.RepoFromRef(r.parentRef), ParentNumber: r.parentNumber, ParentID: r.parentID, SelectedKey: d.Key, Candidate: candidate, Stage: "acceptance", ContentScope: r.scope, OwnerID: r.ownerID}
			receipt, err := h.Apply(ctx, authority, request)
			if err != nil {
				return fmt.Errorf("create approved story %s: %w", d.Key, err)
			}
			if receipt.Outcome != "applied" {
				return fmt.Errorf("create approved story %s: %s: %s", d.Key, receipt.Outcome, receipt.Detail)
			}
		}
	}
	return r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		return s.SettleWhole()
	})
}
