package planbrief

import (
	"strings"
	"testing"
)

func TestExpandBareApprovalBindsTheOneWaitingReview(t *testing.T) {
	ref := strings.Repeat("a", 64)
	old := strings.Repeat("b", 64)
	waiting := func(key, candidate string) PlanStoryState {
		return PlanStoryState{Key: key, Stage: "story", Candidate: candidate, Wait: &PlanWait{ID: "w-" + key, Stage: "story", Candidate: candidate, Kind: "review"}}
	}
	one := PlanState{AssembledWait: ref, Stories: []PlanStoryState{waiting("story-001", "c1"), {Key: "story-002", Stage: "story"}}, StorySet: &PlanStorySetState{Revision: ref}}
	two := PlanState{Stories: []PlanStoryState{waiting("story-001", "c1"), waiting("story-002", "c2")}}
	for _, tc := range []struct {
		name, body, key, want string
		state                 PlanState
		fail                  bool
	}{
		{"bare set", "/approve-plan-set", "", "/approve-plan-set " + ref, one, false},
		{"set with text", "/approve-plan-set looks good", "", "/approve-plan-set " + ref + "\nlooks good", one, false},
		{"set hash kept", "/approve-plan-set " + old, "", "/approve-plan-set " + old, one, false},
		{"set with nothing waiting", "/approve-plan-set", "", "/approve-plan-set", PlanState{}, false},
		{"bare promotion", "/approve-plan set", "", PlanSetPromotionCommand(ref), one, false},
		{"bare story", "/approve-plan", "", "/approve-plan story-001 story c1", one, false},
		{"story with guidance", "/approve-plan ship it\nmore notes", "", "/approve-plan story-001 story c1\nship it\nmore notes", one, false},
		{"explicit story kept", "/approve-plan story-001 story old", "", "/approve-plan story-001 story old", one, false},
		{"wrong story kept", "/approve-plan foreign story c1", "", "/approve-plan foreign story c1", one, false},
		{"short set hash kept", "/approve-plan-set deadbeef", "", "/approve-plan-set deadbeef", one, false},
		{"scoped to its story", "/approve-plan", "story-002", "/approve-plan story-002 story c2", two, false},
		{"several waiting", "/approve-plan", "", "", two, true},
		{"not a command", "please change x", "", "please change x", one, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.state.ExpandBareApproval(tc.body, tc.key)
			if tc.fail {
				if err == nil || !strings.Contains(err.Error(), "/approve-plan story-001 story c1") || !strings.Contains(err.Error(), "/approve-plan story-002 story c2") {
					t.Fatalf("several waiting reviews not listed: %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
