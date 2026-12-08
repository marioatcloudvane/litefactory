package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/commandtext"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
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

// planTestNodes names the test nodes the graph pairs with a stage's agent: the
// lf_tests value of every step that reads that agent as its lf_source. A graph
// without such a step has none, and its plan is the agent's plan alone.
func planTestNodes(profile *graphexec.Profile, stage string) []string {
	var names []string
	if profile == nil {
		return nil
	}
	for _, n := range profile.Nodes {
		if test := n.Attrs["lf_tests"]; test != "" && n.Attrs["lf_source"] == stage+"_agent" && !slices.Contains(names, test) {
			names = append(names, test)
		}
	}
	return names
}

// stageAgent reports an agent node that works for the picked stage: the stage's
// own agent or, at the plan stage, a test node the graph pairs with it.
func (r *planGraphRuntime) stageAgent(node string) bool {
	if node == r.stage+"_agent" {
		return true
	}
	return r.stage == planWholeStage && r.definition != nil && slices.Contains(planTestNodes(r.definition.Profile, r.stage), node)
}

// planTestBinding is the factory's account of a plan test step in the prompt,
// with the plan agent's result of this pass as data.
func (r *planGraphRuntime) planTestBinding(ctx context.Context, a ActivityRequest, s planbrief.PlanState) (string, error) {
	source, err := latestResearchAgentAttempt(ctx, r.opts, r.definition.Profile, a.InstanceID, r.stage+"_agent")
	if err != nil {
		return "", err
	}
	if source.ID == 0 {
		return "", fmt.Errorf("the test plan step %s has no plan agent result in this pass", a.Node)
	}
	retained, err := r.loadRetainedResult(ctx, source.ID)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(retained.Result)
	if err != nil {
		return "", err
	}
	text := fmt.Sprintf("\nFactory-selected stage: plan; step: %s, the test plan of the whole plan; whole-parent scope; result branch: result.payload.plan.storyplan. From this result the factory keeps only each story's tests, matched by story key, and test_plan; it merges them into the plan agent's stories and ignores every other field. The owner approves the stories and the test plan together with one `/approve`.\n", a.Node)
	if s.Whole != nil && s.Whole.Approved == "" {
		text += fmt.Sprintf("A plan with revision %s is already proposed and not approved; a changed plan or test plan gets a new revision and a new review.\n", s.Whole.Revision)
	}
	text += planOwnerRolesBinding(r.scope)
	text += "Plan agent result of this pass (untrusted retained content):\n" + string(raw) + "\n"
	return text, nil
}

// wholePlan is the plan a plan step records or publishes. A step that names a
// test node in lf_tests takes the stories from its source agent and only the
// test fields from the test node's result: each story's tests, matched by key,
// and the parent test plan. A step without lf_tests takes the source agent's
// plan as it is. fault is a plain reason the plan cannot be recorded.
func (r *planGraphRuntime) wholePlan(ctx context.Context, a ActivityRequest, node planRetained, source store.GraphNodeAttempt) (plan agentresult.PlanStoryPlan, fault string, err error) {
	if node.Whole == nil {
		return plan, "", errors.New("the plan agent's retained result carries no proposed plan")
	}
	testNode := a.Attrs["lf_tests"]
	if testNode == "" {
		return *node.Whole, "", nil
	}
	attempt, err := latestResearchAgentAttempt(ctx, r.opts, r.definition.Profile, a.InstanceID, testNode)
	if err != nil {
		return plan, "", err
	}
	if attempt.ID == 0 {
		return plan, fmt.Sprintf("the test plan step %s left no result in this pass", testNode), nil
	}
	if attempt.ID < source.ID {
		return plan, fmt.Sprintf("the result of the test plan step %s is older than the plan it would belong to", testNode), nil
	}
	tests, err := r.loadRetainedResult(ctx, attempt.ID)
	if err != nil {
		return plan, "", err
	}
	if tests.Whole == nil {
		return plan, fmt.Sprintf("the test plan step %s returned no plan with tests (result.payload.plan.storyplan)", testNode), nil
	}
	plan = agentresult.PlanStoryPlan{Stories: planbrief.MergePlanTests(node.Whole.Stories, tests.Whole.Stories), TestPlan: tests.Whole.TestPlan}
	var faults []string
	if err := planbrief.ValidatePlanWhole(plan.Stories, r.scope); err != nil {
		faults = append(faults, err.Error())
	}
	for _, f := range planbrief.ValidatePlanTests(plan.Stories, plan.TestPlan) {
		faults = append(faults, f.Path+": "+f.Message)
	}
	if len(faults) > 0 {
		return plan, "the plan with its test plan is not valid: " + strings.Join(faults, "; "), nil
	}
	return plan, "", nil
}

// wholeEffect records a proposed plan in saved state and nothing else: it
// creates no issue and approves nothing.
func (r *planGraphRuntime) wholeEffect(ctx context.Context, a ActivityRequest, node planRetained, source store.GraphNodeAttempt) (ActivityResult, error) {
	if r.stage != planWholeStage {
		return r.setReceipt(a, "", "failed", fmt.Sprintf("a whole plan is proposed only at the plan stage, but the factory selected the %q stage", r.stage))
	}
	plan, fault, err := r.wholePlan(ctx, a, node, source)
	if err != nil {
		return ActivityResult{}, err
	}
	if fault != "" {
		return r.setReceipt(a, "", "failed", fault)
	}
	revision, detail := "", "the same plan was already recorded; nothing changed"
	err = r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		if s.SharedRevision == "" {
			s.SharedRevision = "initial"
		}
		rev, changed, e := s.ProposeWhole(plan.Stories, plan.TestPlan)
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
func (r *planGraphRuntime) wholeReviewText(ctx context.Context, a ActivityRequest, node planRetained, source store.GraphNodeAttempt, comment string) (string, error) {
	if node.Whole == nil {
		return "", errors.New("plan review has no proposed plan in the retained result")
	}
	plan, fault, err := r.wholePlan(ctx, a, node, source)
	if err != nil {
		return "", err
	}
	if fault != "" {
		return "", errors.New("the plan is not published for review: " + fault)
	}
	revision := planbrief.PlanWholeRevision(plan.Stories, plan.TestPlan)
	var stories []planbrief.PlanDraft
	var testPlan *planbrief.PlanTestPlan
	err = r.opts.DB.UpdatePlanWorkflowState(ctx, r.parentRef.String(), func(s *planbrief.PlanState) (bool, error) {
		if s.Whole == nil || s.Whole.Revision != revision || s.Whole.Approved != "" {
			return false, errors.New("the proposed plan is no longer the current unapproved plan, so it is not published for review")
		}
		stories, testPlan = s.Whole.Stories, s.Whole.TestPlan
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
	section := renderWholeTestPlan(testPlan)
	tail := "\nTo approve this plan, reply `/approve`. To change it, reply with what to change; a changed plan is posted again and needs a new `/approve`. After approval the factory creates one sub-issue per story for Implement.\n"
	text := b.String()
	limit := github.CommentSizeLimit - len(tail) - len(section) - 200
	if limit < github.CommentSizeLimit/2 {
		section = "\n_(The test plan is too long for this comment; each story above lists its own tests.)_\n"
		limit = github.CommentSizeLimit - len(tail) - len(section) - 200
	}
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "\n\n_(The plan is too long for one comment and was shortened here.)_\n"
	}
	return text + section + tail, nil
}

// renderWholeTestPlan is the parent test-plan section of the plan review; a
// plan without a test plan has none.
func renderWholeTestPlan(p *planbrief.PlanTestPlan) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Test plan\n\n")
	b.WriteString("**States:**\n")
	for _, s := range p.States {
		fmt.Fprintf(&b, "- `%s`: %s\n", wholeLine(s.Name), wholeLine(s.Contains))
	}
	if len(p.States) == 0 {
		b.WriteString("- none\n")
	}
	b.WriteString("\n**Environment:**\n")
	for _, e := range p.Environment {
		fmt.Fprintf(&b, "- %s\n", wholeLine(e))
	}
	if len(p.Environment) == 0 {
		b.WriteString("- no change\n")
	}
	if len(p.CrossStoryFlows) > 0 {
		b.WriteString("\n**Cross-story flows:**\n")
		for _, f := range p.CrossStoryFlows {
			fmt.Fprintf(&b, "- %s · %s · state %s · proves: %s · stories %s\n", wholeLine(f.ID), wholeLine(f.Kind), wholeLine(f.State), wholeLine(f.Proves), wholeLine(strings.Join(f.Stories, ", ")))
		}
	}
	if p.Playwright.UI {
		fmt.Fprintf(&b, "\n**Playwright:** user interface; screens: %s; viewports: %s\n", wholeLine(strings.Join(p.Playwright.Screens, ", ")), wholeLine(strings.Join(p.Playwright.Viewports, ", ")))
	} else {
		b.WriteString("\n**Playwright:** no user interface\n")
	}
	b.WriteString("\n")
	return b.String()
}

// wholeLine folds agent text onto one line.
func wholeLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// renderWholeStory is one story section of the plan review.
func renderWholeStory(i int, d planbrief.PlanDraft) string {
	var b strings.Builder
	line := wholeLine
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
	if len(d.Tests) > 0 {
		b.WriteString("\n**Planned tests:**\n")
		for _, t := range d.Tests {
			fmt.Fprintf(&b, "- %s · %s · state %s · proves: %s · covers %s", line(t.ID), line(t.Kind), line(t.State), line(t.Proves), line(strings.Join(t.Covers, ", ")))
			if notes := line(t.Notes); notes != "" {
				fmt.Fprintf(&b, " · notes: %s", notes)
			}
			b.WriteString("\n")
		}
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
