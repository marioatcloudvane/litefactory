package turn

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	ar "github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// tpTestPlan is the parent test plan the scripted test manager returns.
func tpTestPlan() *planbrief.PlanTestPlan {
	return &planbrief.PlanTestPlan{
		States:          []planbrief.PlanTestState{{Name: "parent-researched", Contains: "a parent issue with a research brief"}, {Name: "plan-fixtures", Contains: "sample plan results"}},
		Environment:     []string{"fake issue tracker"},
		CrossStoryFlows: []planbrief.PlanTestFlow{{ID: "TP-X01", Kind: "e2e", State: "parent-researched", Proves: "the export feeds the import", Stories: []string{"story-001", "story-002"}}},
		Playwright:      planbrief.PlanPlaywright{UI: true, Screens: []string{"Plan review screen"}, Viewports: []string{"desktop"}},
	}
}

// tpManagerStories is the test manager's answer to the plan agent's stories: it
// adds each story's test entries and also edits the first story, an edit the
// factory must drop. revised changes what story-002's entry proves.
func tpManagerStories(agentStories []planbrief.PlanDraft, revised bool) []planbrief.PlanDraft {
	stories := slices.Clone(agentStories)
	stories[0].Name = "Export everything"
	stories[0].InScope = []string{"Export", "Bulk export"}
	stories[0].Criteria = []planbrief.PlanCriterion{{ID: "AC-001", Text: "Export works fast", ProofMethod: "Unit test"}}
	stories[0].Tests = []planbrief.PlanTestEntry{
		{ID: "TP-001", Kind: "e2e", State: "parent-researched", Proves: "the export runs end to end", Covers: []string{"AC-001"}},
		{ID: "TP-002", Kind: "integration", State: "plan-fixtures", Proves: "the export file is readable", Covers: []string{"AC-001"}},
	}
	proves := "the import reads the export"
	if revised {
		proves = "the CSV import reads the export"
	}
	stories[1].Tests = []planbrief.PlanTestEntry{{ID: "TP-003", Kind: "integration", State: "plan-fixtures", Proves: proves, Covers: []string{"AC-001"}}}
	return stories
}

// tpRun is the named state parent-researched: a parent issue with a graph Plan
// session, the fake issue tracker, and a scripted plan agent and test manager
// answering by graph node.
type tpRun struct {
	f      *fixture
	remote *graphPlanHTTP
	base   Request
	forge  *fakeForge
	nodes  []string
}

func parentResearched(t *testing.T) *tpRun {
	t.Helper()
	run := &tpRun{}
	plans := wholePlans()
	agentCalls, managerCalls := 0, 0
	runner := lifecycleMCPHost(func(_ context.Context, req agent.Request) (*agent.RunResult, error) {
		if req.Graph == nil {
			t.Fatal("Plan ran outside the graph")
		}
		run.nodes = append(run.nodes, req.Graph.Node)
		var plan ar.PlanStoryPlan
		switch req.Graph.Node {
		case "plan_agent":
			agentCalls++
			plan = ar.PlanStoryPlan{Stories: plans[min(agentCalls, len(plans))-1]}
		case "plan_test":
			managerCalls++
			plan = ar.PlanStoryPlan{Stories: tpManagerStories(plans[min(managerCalls, len(plans))-1], managerCalls > 1), TestPlan: tpTestPlan()}
		default:
			t.Fatalf("unexpected Plan node %q", req.Graph.Node)
		}
		result := ar.Result{Outcome: "completed", Comment: "The plan for the parent.", Payload: ar.Payload{Plan: &ar.Plan{StoryPlan: &plan}}}
		envelope, err := json.Marshal(ar.ResearchNode{Version: 1, Response: "done", Result: result})
		mustProgress(t, err)
		submitLiveResult(t, req, string(envelope))
		return &agent.RunResult{Outcome: agent.OutcomeSucceeded, ResultText: string(envelope), FinishedAt: time.Now()}, nil
	})
	run.f, run.remote, run.base, run.forge = setupGraphPlanFixture(t, runner, false)
	return run
}

func (r *tpRun) reviews() []string {
	return setFlowParentPosts(r.f, r.forge, "reply `/approve`")
}

// subIssueBody returns the body of the created sub-issue whose title names the story.
func (r *tpRun) subIssueBody(t *testing.T, name string) string {
	t.Helper()
	r.remote.mu.Lock()
	defer r.remote.mu.Unlock()
	for _, child := range r.remote.children {
		title, _ := child["title"].(string)
		if strings.HasSuffix(title, ": "+name) {
			body, _ := child["body"].(string)
			return body
		}
	}
	t.Fatalf("no sub-issue titled %q", name)
	return ""
}

func requireAll(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

func requireNone(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(text, w) {
			t.Fatalf("%s shows %q:\n%s", what, w, text)
		}
	}
}

// TP-001: /plan runs the plan agent and then the test manager, and publishes one
// review showing the stories and the test plan.
func TestTP001_PlanPublishesStoriesWithTestPlan(t *testing.T) {
	r := parentResearched(t)
	executeWholePlan(t, r.f, r.base)
	if !slices.Equal(r.nodes, []string{"plan_agent", "plan_test"}) {
		t.Fatalf("Plan ran %v, want plan_agent then plan_test", r.nodes)
	}
	posts := r.reviews()
	if len(posts) != 1 {
		t.Fatalf("want one plan review on the parent, got %d", len(posts))
	}
	review := posts[0]
	requireAll(t, "the review", review,
		// the plan agent's stories
		"Export", "Import", "story-001", "story-002", "AC-001",
		// the parent test plan: states, environment, cross-story flow, screens
		"parent-researched", "plan-fixtures", "fake issue tracker",
		"TP-X01", "the export feeds the import", "Plan review screen",
		// each story's entries: id, kind, state, proves, covers
		"TP-001", "TP-002", "TP-003", "e2e", "integration",
		"the export runs end to end", "the export file is readable", "the import reads the export",
	)
	// The test manager's story edits are not published.
	requireNone(t, "the review", review, "Export everything", "Bulk export", "Export works fast")

	state := graphPlanState(t, r.f)
	if state.Whole == nil || state.Whole.Published != state.Whole.Revision || state.Whole.Approved != "" {
		t.Fatalf("proposed plan state %+v", state.Whole)
	}
	if state.Whole.TestPlan == nil || len(state.Whole.TestPlan.States) != 2 {
		t.Fatalf("the recorded plan has no test plan: %+v", state.Whole.TestPlan)
	}
	// Only the test fields were merged: the recorded stories are the plan agent's.
	want := wholePlans()[0]
	for i, d := range state.Whole.Stories {
		if d.Name != want[i].Name || !slices.Equal(d.InScope, want[i].InScope) || d.Criteria[0].Text != want[i].Criteria[0].Text {
			t.Fatalf("%s took the test manager's edit: %+v", d.Key, d)
		}
		if len(d.Tests) == 0 {
			t.Fatalf("%s has no test entries", d.Key)
		}
	}
	if r.remote.creates != 0 {
		t.Fatalf("proposing created %d issues", r.remote.creates)
	}
}

// TP-003: a change reply reruns both agents and makes a new plan revision; an
// approval of the old review is refused; the new /approve creates sub-issues
// whose bodies each show their own test entries.
func TestTP003_ChangeRerunsBothAndApprovalCreatesStoriesWithTheirTests(t *testing.T) {
	r := parentResearched(t)
	executeWholePlan(t, r.f, r.base)
	first := graphPlanState(t, r.f).Whole.Revision

	executeWholePlan(t, r.f, nextTrigger(r.base, 800, "Please make the second story CSV only."))
	if !slices.Equal(r.nodes, []string{"plan_agent", "plan_test", "plan_agent", "plan_test"}) {
		t.Fatalf("the change reply ran %v, want both agents again", r.nodes)
	}
	state := graphPlanState(t, r.f)
	second := state.Whole.Revision
	if second == first || state.Whole.Approved != "" || state.Whole.Published != second {
		t.Fatalf("revised plan: first=%s whole=%+v", first, state.Whole)
	}
	posts := r.reviews()
	if len(posts) != 2 {
		t.Fatalf("want the revised plan posted again, got %d reviews", len(posts))
	}
	requireAll(t, "the revised review", posts[1], "Import CSV", "the CSV import reads the export", "TP-X01")

	// While the old review is the last one posted (the revised plan is
	// recorded but its review is not), /approve is refused: it cannot approve
	// the plan the owner has not seen.
	mustProgress(t, r.f.db.UpdatePlanWorkflowState(t.Context(), r.f.ref().String(), func(s *planbrief.PlanState) (bool, error) {
		s.Whole.Published = first
		return true, nil
	}))
	out, err := Execute(t.Context(), r.f.opts, promoteTrigger(r.base, 801, 7, "/approve"))
	if err != nil || !strings.Contains(out.Reason, "no plan is waiting") {
		t.Fatalf("approval of the old review: err=%v reason=%q", err, out.Reason)
	}
	if s := graphPlanState(t, r.f); s.Whole.Approved != "" || r.remote.creates != 0 {
		t.Fatalf("the old approval changed the plan: %+v creates=%d", s.Whole, r.remote.creates)
	}
	mustProgress(t, r.f.db.UpdatePlanWorkflowState(t.Context(), r.f.ref().String(), func(s *planbrief.PlanState) (bool, error) {
		s.Whole.Published = second
		return true, nil
	}))

	out = executeGraphPlan(t, r.f, promoteTrigger(r.base, 802, 7, "/approve"))
	if !out.Succeeded() {
		t.Fatalf("approval run: %+v logs=%s", out, r.f.logs.String())
	}
	if len(r.nodes) != 4 {
		t.Fatalf("approval ran an agent: %v", r.nodes)
	}
	state = graphPlanState(t, r.f)
	if state.Whole.Approved != second || len(state.Stories) != 2 || r.remote.creates != 2 {
		t.Fatalf("approved plan: whole=%+v stories=%d creates=%d", state.Whole, len(state.Stories), r.remote.creates)
	}

	export := r.subIssueBody(t, "Export")
	requireAll(t, "story-001's sub-issue", export, "TP-001", "TP-002", "the export runs end to end", "the export file is readable", "parent-researched", "e2e", "AC-001")
	requireNone(t, "story-001's sub-issue", export, "TP-003", "the CSV import reads the export", "Export everything")
	imp := r.subIssueBody(t, "Import CSV")
	requireAll(t, "story-002's sub-issue", imp, "TP-003", "the CSV import reads the export", "plan-fixtures", "integration")
	requireNone(t, "story-002's sub-issue", imp, "TP-001", "TP-002", "the export runs end to end")
}
