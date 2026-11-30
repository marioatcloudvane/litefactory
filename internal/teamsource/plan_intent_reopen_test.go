package teamsource

import (
	"testing"

	"github.com/cloudvane/litefactory/internal/planbrief"
)

// An owner who changes a story's intent at its technical stage gets the story
// stage reopened, as docs/workflow/plan-graph.md promises (#1574): a technical
// result that selects intent moves the story back to the story stage and drops
// its approval.
func TestPlanTechnicalIntentChangeReopensStoryStage(t *testing.T) {
	t.Parallel()
	draft := planbrief.PlanDraft{Key: "story-001", Name: "Login access", UserStory: planbrief.UserStoryContent{Actor: "owner", Want: "login access", Benefit: "safe cutover"}, Problem: "Existing logins keep unchanged access until story-006", InScope: []string{"Access"}, NotInScope: []string{}}
	s := planbrief.PlanState{SharedRevision: "initial"}
	if err := s.PutCandidate(draft, "story", "plan-1"); err != nil {
		t.Fatal(err)
	}
	ref, err := s.ReviewRevision("story-001", "story")
	if err != nil {
		t.Fatal(err)
	}
	s.Stories[0].Approvals["story"] = ref
	s.Stories[0].Stage = "technical"
	technical := draft
	technical.Architecture = &planbrief.PlanArchitecture{General: []planbrief.GeneralDecision{{Area: "Access", Decision: "Migrated grants", Rationale: "Explicit grants"}}}
	technical.Problem = "Existing logins get explicit migrated grants"
	merged, err := planbrief.MergePlanDraft(s.Stories[0].Draft, technical, []string{"intent", "architecture"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PutCandidate(merged, "technical", "plan-2"); err != nil {
		t.Fatal(err)
	}
	if item := s.Stories[0]; item.Stage != "story" || item.Approvals["story"] != "" {
		t.Fatalf("technical intent change did not reopen the story stage: stage=%s approvals=%v", item.Stage, item.Approvals)
	}
}
