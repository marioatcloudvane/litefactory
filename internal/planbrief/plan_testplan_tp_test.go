package planbrief_test

import (
	"reflect"
	"testing"

	"github.com/cloudvane/litefactory/internal/planbrief"
)

// tpPlan is one sample plan result: its stories and its parent test plan.
type tpPlan struct {
	Stories  []planbrief.PlanDraft
	TestPlan *planbrief.PlanTestPlan
}

// tpFixtures is the named state plan-fixtures: sample plan results, valid and
// broken, and a test-manager result that edits a story besides adding tests.
type tpFixtures struct {
	Valid, NoTestPlan, Unit, UnknownKind, MissingCriterion, AutoUncovered tpPlan
	// PlanAgent is what the plan agent proposed; TestManager is the test
	// manager's answer to it, which renames a story, changes its criteria and
	// scope, and adds the test entries.
	PlanAgent, TestManager []planbrief.PlanDraft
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

func tpTests(key string) []planbrief.PlanTestEntry {
	if key == "story-001" {
		return []planbrief.PlanTestEntry{
			{ID: "TP-001", Kind: "e2e", State: "parent-researched", Proves: "the export runs end to end", Covers: []string{"AC-001"}},
			{ID: "TP-002", Kind: "integration", State: "plan-fixtures", Proves: "the export file is readable", Covers: []string{"AC-001", "AC-002"}},
		}
	}
	return []planbrief.PlanTestEntry{{ID: "TP-003", Kind: "e2e", State: "parent-researched", Proves: "the import reads the export", Covers: []string{"AC-001"}}}
}

func tpValidStories() []planbrief.PlanDraft {
	stories := []planbrief.PlanDraft{tpStory("story-001", "Export"), tpStory("story-002", "Import", "story-001")}
	for i := range stories {
		stories[i].Tests = tpTests(stories[i].Key)
	}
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

	f.PlanAgent = []planbrief.PlanDraft{tpStory("story-001", "Export"), tpStory("story-002", "Import", "story-001")}
	f.TestManager = tpValidStories()
	edited := &f.TestManager[0]
	edited.Name = "Export everything"
	edited.InScope = []string{"Export", "Bulk export"}
	edited.Criteria = append(edited.Criteria, planbrief.PlanCriterion{ID: "AC-003", Text: "Export is fast", ProofMethod: "(Auto) e2e test"})
	edited.UserStory.Want = "to export everything"
	f.TestManager[1].NotInScope = []string{"Streaming import"}
	return f
}

// TP-004: the test manager's story edits are dropped; only its test entries are
// merged into the plan agent's stories.
func TestTP004_MergeKeepsOnlyTestFields(t *testing.T) {
	f := planFixtures()
	agentBefore := planFixtures().PlanAgent
	merged := planbrief.MergePlanTests(f.PlanAgent, f.TestManager)
	if len(merged) != len(f.PlanAgent) {
		t.Fatalf("merged %d stories, want the plan agent's %d", len(merged), len(f.PlanAgent))
	}
	for i, got := range merged {
		want := agentBefore[i]
		if got.Key != want.Key || got.Name != want.Name || got.UserStory.Want != want.UserStory.Want {
			t.Fatalf("story %d took the test manager's edit: %q %q, want %q %q", i, got.Name, got.UserStory.Want, want.Name, want.UserStory.Want)
		}
		if !reflect.DeepEqual(got.Criteria, want.Criteria) || !reflect.DeepEqual(got.InScope, want.InScope) || !reflect.DeepEqual(got.NotInScope, want.NotInScope) || !reflect.DeepEqual(got.Tasks, want.Tasks) {
			t.Fatalf("%s took the test manager's criteria or scope: %+v", got.Key, got)
		}
		if !reflect.DeepEqual(got.Tests, f.TestManager[i].Tests) {
			t.Fatalf("%s tests = %+v, want the test manager's %+v", got.Key, got.Tests, f.TestManager[i].Tests)
		}
		// Apart from the test entries the merged story is the plan agent's story.
		got.Tests = nil
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s differs from the plan agent's story beyond its tests:\n got %+v\nwant %+v", got.Key, got, want)
		}
	}
	if !reflect.DeepEqual(f.PlanAgent, agentBefore) {
		t.Fatal("the merge changed the plan agent's input stories")
	}
	// The merged plan is a valid plan with its test plan.
	if faults := planbrief.ValidatePlanTests(merged, tpTestPlan()); len(faults) != 0 {
		t.Fatalf("the merged plan is refused: %+v", faults)
	}
}

// TP-004: the fixtures behave as named under the plan-test rules, so the
// integration tests elsewhere can rely on them.
func TestTP004_FixturesValidateAsNamed(t *testing.T) {
	f := planFixtures()
	for name, p := range map[string]tpPlan{"valid": f.Valid, "no test plan": f.NoTestPlan} {
		if faults := planbrief.ValidatePlanTests(p.Stories, p.TestPlan); len(faults) != 0 {
			t.Fatalf("%s refused: %+v", name, faults)
		}
	}
	for _, tt := range []struct {
		name string
		plan tpPlan
		path string
	}{
		{"unit", f.Unit, "stories[0].tests[1].kind"},
		{"unknown kind", f.UnknownKind, "stories[0].tests[1].kind"},
		{"missing criterion", f.MissingCriterion, "stories[0].tests[0].covers[0]"},
		{"auto uncovered", f.AutoUncovered, "stories[0].criteria[1]"},
	} {
		faults := planbrief.ValidatePlanTests(tt.plan.Stories, tt.plan.TestPlan)
		found := false
		for _, fault := range faults {
			found = found || fault.Path == tt.path
		}
		if !found {
			t.Fatalf("%s: want a fault at %s, got %+v", tt.name, tt.path, faults)
		}
	}
}
