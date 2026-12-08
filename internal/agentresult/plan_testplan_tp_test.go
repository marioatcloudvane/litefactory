package agentresult_test

import (
	"testing"

	ar "github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// tpPlan is one sample plan result: its stories and its parent test plan.
type tpPlan struct {
	Stories  []planbrief.PlanDraft
	TestPlan *planbrief.PlanTestPlan
}

// tpFixtures is the named state plan-fixtures: sample whole-plan results, the
// valid ones and one for each broken test plan.
type tpFixtures struct {
	Valid, NoTestPlan, Unit, UnknownKind, MissingCriterion, AutoUncovered tpPlan
}

func tpStory(key, name string, deps ...string) planbrief.PlanDraft {
	if deps == nil {
		deps = []string{}
	}
	return planbrief.PlanDraft{
		Key: key, Name: name,
		UserStory:    planbrief.UserStoryContent{Actor: "owner", Want: "to " + name, Benefit: "the work is done", Notes: []string{}},
		Problem:      "The owner asked for " + name,
		InScope:      []string{name},
		NotInScope:   []string{},
		Architecture: &planbrief.PlanArchitecture{General: []planbrief.GeneralDecision{{Area: "Reuse", Decision: "Extend the existing code", Rationale: "Smallest change"}}},
		Criteria: []planbrief.PlanCriterion{
			{ID: "AC-001", Text: name + " works", ProofMethod: "(Auto) e2e test"},
			{ID: "AC-002", Text: name + " reads well", ProofMethod: "Owner review"},
		},
		Tasks:        []planbrief.TaskContent{{ID: "T-001", Description: "Build " + name, OwnerRole: "go-implementation-engineer", CriterionIDs: []string{"AC-001", "AC-002"}, DependsOn: []string{}}},
		Dependencies: planbrief.DependencyContent{StoryKeys: deps, IssueRefs: []string{}},
	}
}

func tpTestPlan() *planbrief.PlanTestPlan {
	return &planbrief.PlanTestPlan{
		States:          []planbrief.PlanTestState{{Name: "parent-researched", Contains: "a parent issue with a research brief"}, {Name: "plan-fixtures", Contains: "sample plan results"}},
		Environment:     []string{"fake issue tracker"},
		CrossStoryFlows: []planbrief.PlanTestFlow{{ID: "TP-X01", Kind: "e2e", State: "parent-researched", Proves: "the export feeds the import", Stories: []string{"story-001", "story-002"}}},
		Playwright:      planbrief.PlanPlaywright{UI: true, Screens: []string{"Plan review"}, Viewports: []string{"desktop"}},
	}
}

func tpValidStories() []planbrief.PlanDraft {
	stories := []planbrief.PlanDraft{tpStory("story-001", "Export"), tpStory("story-002", "Import", "story-001")}
	stories[0].Tests = []planbrief.PlanTestEntry{
		{ID: "TP-001", Kind: "e2e", State: "parent-researched", Proves: "the export runs end to end", Covers: []string{"AC-001"}},
		{ID: "TP-002", Kind: "integration", State: "plan-fixtures", Proves: "the export file is readable", Covers: []string{"AC-001", "AC-002"}},
	}
	stories[1].Tests = []planbrief.PlanTestEntry{{ID: "TP-003", Kind: "e2e", State: "parent-researched", Proves: "the import reads the export", Covers: []string{"AC-001"}}}
	return stories
}

func planFixtures() tpFixtures {
	var f tpFixtures
	f.Valid = tpPlan{Stories: tpValidStories(), TestPlan: tpTestPlan()}
	f.NoTestPlan = tpPlan{Stories: []planbrief.PlanDraft{tpStory("story-001", "Export"), tpStory("story-002", "Import", "story-001")}}
	f.Unit = tpPlan{Stories: tpValidStories(), TestPlan: tpTestPlan()}
	f.Unit.Stories[0].Tests[1].Kind = "unit"
	f.UnknownKind = tpPlan{Stories: tpValidStories(), TestPlan: tpTestPlan()}
	f.UnknownKind.Stories[0].Tests[1].Kind = "smoke"
	f.MissingCriterion = tpPlan{Stories: tpValidStories(), TestPlan: tpTestPlan()}
	f.MissingCriterion.Stories[0].Tests[0].Covers = []string{"AC-009"}
	f.AutoUncovered = tpPlan{Stories: tpValidStories(), TestPlan: tpTestPlan()}
	f.AutoUncovered.Stories[0].Criteria[1].ProofMethod = "(Auto) integration test"
	f.AutoUncovered.Stories[0].Tests[1].Covers = []string{"AC-001"}
	return f
}

// tpWholeContext is the trusted context of a graph Plan node at the plan stage.
func tpWholeContext() ar.Context {
	return ar.Context{SchemaVersion: 1, Mode: "plan", WorkflowVersion: 2, QuestionsAllowed: true, PlanScope: planbrief.TaskOwnerScope(), PlanGraph: &ar.PlanGraphBinding{Stage: "plan", Candidate: "plan-1-2", RequestID: "plan-request-1-2", Upstream: []string{}, SharedRevision: "initial"}}
}

func tpResult(t *testing.T, p tpPlan) []byte {
	t.Helper()
	plan := ar.PlanStoryPlan{Stories: p.Stories, TestPlan: p.TestPlan}
	return []byte(`{"result":{"outcome":"completed","comment":"Proposed.","payload":{"plan":{"storyplan":` + string(mustJSON(t, plan)) + `}}}}`)
}

// TP-002: the result validator accepts a plan with a valid test plan and a plan
// without any test plan, and refuses each broken test plan with a test_plan
// diagnostic whose path names the faulty element.
func TestTP002_ResultValidatorJudgesTheTestPlan(t *testing.T) {
	f := planFixtures()
	for name, p := range map[string]tpPlan{"valid with test plan": f.Valid, "no test plan": f.NoTestPlan} {
		t.Run(name, func(t *testing.T) {
			if _, d := ar.Create(tpResult(t, p), tpWholeContext()); !d.Valid {
				t.Fatalf("refused: %v", diagnosticCodes(d))
			}
		})
	}
	base := "$.result.payload.plan.storyplan."
	for _, tt := range []struct {
		name string
		plan tpPlan
		path string
	}{
		{"unit entry", f.Unit, base + "stories[0].tests[1].kind"},
		{"unknown kind", f.UnknownKind, base + "stories[0].tests[1].kind"},
		{"covers a missing criterion", f.MissingCriterion, base + "stories[0].tests[0].covers[0]"},
		{"auto criterion without an entry", f.AutoUncovered, base + "stories[0].criteria[1]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, d := ar.Create(tpResult(t, tt.plan), tpWholeContext())
			if d.Valid || !hasDiagnostic(d, tt.path, "test_plan") {
				t.Fatalf("want %s test_plan, got %v", tt.path, diagnosticCodes(d))
			}
		})
	}
}
