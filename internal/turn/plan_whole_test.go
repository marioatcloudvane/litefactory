package turn

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	ar "github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// wholeDraft is one complete story of a whole plan.
func wholeDraft(key, name string, deps ...string) planbrief.PlanDraft {
	if deps == nil {
		deps = []string{}
	}
	return planbrief.PlanDraft{
		Key: key, Name: name,
		UserStory:    planbrief.UserStoryContent{Actor: "owner", Want: "to " + strings.ToLower(name), Benefit: "the work is done", Notes: []string{}},
		Problem:      "The owner asked for " + name,
		InScope:      []string{name},
		NotInScope:   []string{},
		Architecture: &planbrief.PlanArchitecture{General: []planbrief.GeneralDecision{{Area: "Reuse", Decision: "Extend the existing code", Rationale: "Smallest change"}}},
		Criteria:     []planbrief.PlanCriterion{{ID: "AC-001", Text: name + " works", ProofMethod: "Unit test"}},
		Tasks:        []planbrief.TaskContent{{ID: "T-001", Description: "Build " + name, OwnerRole: "go-implementation-engineer", CriterionIDs: []string{"AC-001"}, DependsOn: []string{}}},
		Dependencies: planbrief.DependencyContent{StoryKeys: deps, IssueRefs: []string{}},
	}
}

// wholeFlowFixture is a graph Plan session with an empty scope whose fake plan
// agent proposes plans[n] on its n-th call (repeating the last one). Its test
// step answers with the plan agent's latest stories; calls counts plan agent
// calls only.
func wholeFlowFixture(t *testing.T, plans [][]planbrief.PlanDraft) (*fixture, *graphPlanHTTP, Request, *fakeForge, *int) {
	t.Helper()
	calls := 0
	runner := lifecycleMCPHost(func(_ context.Context, req agent.Request) (*agent.RunResult, error) {
		if !strings.Contains(req.Prompt, "Factory-selected stage: plan;") {
			t.Fatalf("a staged Plan role ran for a parent without stories:\n%s", req.Prompt)
		}
		if req.Graph == nil || req.Graph.Node != "plan_test" {
			calls++
		}
		stories := plans[min(max(calls, 1), len(plans))-1]
		result := ar.Result{Outcome: "completed", Comment: "One story per requested outcome.", Payload: ar.Payload{Plan: &ar.Plan{StoryPlan: &ar.PlanStoryPlan{Stories: stories}}}}
		envelope, err := json.Marshal(ar.ResearchNode{Version: 1, Response: "done", Result: result})
		mustProgress(t, err)
		submitLiveResult(t, req, string(envelope))
		return &agent.RunResult{Outcome: agent.OutcomeSucceeded, ResultText: string(envelope), FinishedAt: time.Now()}, nil
	})
	f, remote, base, forge := setupGraphPlanFixture(t, runner, false)
	return f, remote, base, forge, &calls
}

// executeWholePlan runs one owner comment and then, as the daemon does, every
// graph step it leaves owed: a run advances one agent step, so the plan agent's
// run parks on the test step and a follow-up run carries the plan to review.
func executeWholePlan(t *testing.T, f *fixture, req Request) Result {
	t.Helper()
	out := executeGraphPlan(t, f, req)
	drainGraphSteps(t, f, req)
	return out
}

func wholePlans() [][]planbrief.PlanDraft {
	return [][]planbrief.PlanDraft{
		{wholeDraft("story-001", "Export"), wholeDraft("story-002", "Import", "story-001")},
		{wholeDraft("story-001", "Export"), wholeDraft("story-002", "Import CSV", "story-001")},
	}
}

// One plan is posted on the parent, one bare /approve creates one sub-issue per
// story from the approved text and makes the plan ready for Implement, without
// any per-story stage or agent run.
func TestPlanWhole_OneApprovalCreatesStoriesAndReadiesImplement(t *testing.T) {
	f, remote, base, forge, calls := wholeFlowFixture(t, wholePlans())
	executeWholePlan(t, f, base)
	state := graphPlanState(t, f)
	if state.Whole == nil || state.Whole.Published != state.Whole.Revision || state.Whole.Approved != "" || len(state.Stories) != 0 {
		t.Fatalf("proposed plan state %+v", state.Whole)
	}
	posts := setFlowParentPosts(f, forge, "reply `/approve`")
	if len(posts) != 1 || !strings.Contains(posts[0], "Export") || !strings.Contains(posts[0], "AC-001") || !strings.Contains(posts[0], "Technical approach") {
		t.Fatalf("the whole plan is not on the parent: %q", posts)
	}
	if remote.creates != 0 {
		t.Fatalf("proposing created %d issues", remote.creates)
	}

	// Someone else's /approve is refused and changes nothing.
	out, err := Execute(t.Context(), f.opts, promoteTrigger(base, 850, 99, "/approve"))
	if err != nil || !strings.Contains(out.Reason, "only the authenticated owner") {
		t.Fatalf("non-owner approval: err=%v reason=%q", err, out.Reason)
	}

	out = executeGraphPlan(t, f, promoteTrigger(base, 851, 7, "/approve"))
	if !out.Succeeded() {
		t.Fatalf("approval run: %+v logs=%s", out, f.logs.String())
	}
	if *calls != 1 {
		t.Fatalf("approval ran an agent: %d calls", *calls)
	}
	state = graphPlanState(t, f)
	if state.Whole.Approved != state.Whole.Revision || len(state.Stories) != 2 || state.AssembledApproval != state.PlanSetRevision() || state.SavedRevision != state.PlanSetRevision() {
		t.Fatalf("approved plan state: whole=%+v stories=%d", state.Whole, len(state.Stories))
	}
	for _, item := range state.Stories {
		for _, stage := range []string{"story", "technical", "acceptance"} {
			if item.Approvals[stage] == "" || item.ApprovedBy[stage] != planbrief.ApprovalByOwner {
				t.Fatalf("%s lacks the owner's %s approval: %+v", item.Key, stage, item.Approvals)
			}
		}
	}
	drafts, err := f.db.ListPlanStoryDrafts(t.Context(), f.ref().String())
	mustProgress(t, err)
	if len(drafts) != 2 || remote.creates != 2 {
		t.Fatalf("stories=%d creates=%d", len(drafts), remote.creates)
	}
	for _, d := range drafts {
		if d.IssueID == 0 || !remote.attached[d.IssueNumber] {
			t.Fatalf("%s has no attached sub-issue: %+v", d.Key, d)
		}
	}
	feature, err := f.db.GetManagedFeature(t.Context(), f.ref().String())
	mustProgress(t, err)
	if !feature.Ready {
		t.Fatal("the approved plan is not ready for Implement")
	}
	stories, err := f.db.ListManagedStories(t.Context(), f.ref().String(), feature.Generation)
	mustProgress(t, err)
	if len(stories) != 2 || stories[1].Key != "story-002" || len(stories[1].Dependencies) != 1 || stories[1].Dependencies[0] != "story-001" {
		t.Fatalf("managed stories for Implement: %+v", stories)
	}
}

// Plain feedback makes Plan revise and post the plan again; the revised plan
// carries no approval, and /approve before any review is refused.
func TestPlanWhole_FeedbackRevisesWithoutCarryingApproval(t *testing.T) {
	f, remote, base, forge, calls := wholeFlowFixture(t, wholePlans())

	out, err := Execute(t.Context(), f.opts, promoteTrigger(base, 790, 7, "/approve"))
	if err != nil || !strings.Contains(out.Reason, "no plan is waiting") {
		t.Fatalf("approval before any plan: err=%v reason=%q", err, out.Reason)
	}

	executeWholePlan(t, f, base)
	first := graphPlanState(t, f).Whole.Revision
	executeWholePlan(t, f, nextTrigger(base, 800, "Please make the second story CSV only."))
	state := graphPlanState(t, f)
	if *calls != 2 || state.Whole.Revision == first || state.Whole.Approved != "" || state.Whole.Published != state.Whole.Revision {
		t.Fatalf("revised plan: calls=%d whole=%+v", *calls, state.Whole)
	}
	if posts := setFlowParentPosts(f, forge, "reply `/approve`"); len(posts) != 2 || !strings.Contains(posts[1], "Import CSV") {
		t.Fatalf("the revised plan is not posted again: %d posts", len(posts))
	}
	if remote.creates != 0 || len(state.Stories) != 0 {
		t.Fatal("feedback created stories")
	}
	executeGraphPlan(t, f, promoteTrigger(base, 801, 7, "/approve"))
	if state = graphPlanState(t, f); state.Whole.Approved != state.Whole.Revision || state.Stories[1].Draft.Name != "Import CSV" {
		t.Fatalf("approval did not apply to the revised plan: %+v", state.Whole)
	}
}

// A parent that already has stories from the staged flow keeps it: the pick
// never offers the plan stage, and an in-flight story keeps its stage.
func TestPlanWhole_InFlightStagedTaskKeepsItsStages(t *testing.T) {
	staged := planbrief.PlanState{SharedRevision: "initial", Stories: []planbrief.PlanStoryState{{Key: "story-001", Stage: "technical", Candidate: "c1", Approvals: map[string]string{}, Draft: wholeDraft("story-001", "Export")}}}
	if staged.WholeOpen() {
		t.Fatal("a parent with stories is offered the whole plan")
	}
	pick, err := pickPlanStep(staged, "", map[string]bool{})
	mustProgress(t, err)
	if pick.Stage == planWholeStage {
		t.Fatalf("staged parent picked %+v", pick)
	}
	if _, _, err = staged.ProposeWhole([]planbrief.PlanDraft{wholeDraft("story-001", "Export")}, nil); err == nil {
		t.Fatal("a whole plan replaced in-flight stories")
	}
	empty, err := pickPlanStep(planbrief.PlanState{SharedRevision: "initial"}, "", nil)
	mustProgress(t, err)
	if empty.Stage != planWholeStage {
		t.Fatalf("a new parent picked %+v, want the plan stage", empty)
	}
}
