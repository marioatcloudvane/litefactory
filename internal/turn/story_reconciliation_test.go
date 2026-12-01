package turn

import (
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/harness"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

func reconciliationPublicationFixture(t *testing.T) (*preparation, typedPublicationOptions, *typedPlanForge) {
	t.Helper()
	_, prep, o, forge := typedPublicationFixture(t)
	forge.issues[0].State = github.StateOpen
	return prep, o, forge
}

// Approval takes a story as it stands in the tracker, whatever the owner
// changed after Plan publication; criteria are numbered by order.
func TestApprovalTakesTrackerText(t *testing.T) {
	for _, edit := range []string{"String must be\n  x", "String must be y"} {
		t.Run(edit, func(t *testing.T) {
			prep, o, forge := reconciliationPublicationFixture(t)
			forge.issues[0].Body = strings.Replace(forge.issues[0].Body, "String must be x", edit, 1)
			feature, err := o.DB.GetManagedFeature(t.Context(), o.Parent.String())
			mustProgress(t, err)
			revisions, err := readScopeForApproval(t.Context(), Options{DB: o.DB, SubIssueCreator: forge}, prep.ref, feature)
			mustProgress(t, err)
			if len(revisions) != 1 || !strings.Contains(revisions[0].Body, "AC-001: "+edit) || forge.updates != 0 {
				t.Fatalf("approval did not take the tracker text: %+v", revisions)
			}
			ids, err := storyCriterionIDs(t.Context(), o.DB, o.Parent.String(), 1, "US-001", revisions[0].Hash, revisions[0].Body)
			mustProgress(t, err)
			if len(ids) == 0 || ids[0] != "AC-001" {
				t.Fatalf("criteria not numbered by order: %v", ids)
			}
		})
	}
}

// An approved story edited in the tracker reaches Implement as edited; an
// unapproved story is still refused.
func TestImplementUsesTrackerTextOfApprovedStory(t *testing.T) {
	prep, o, forge := reconciliationPublicationFixture(t)
	opts := Options{DB: o.DB, SubIssueCreator: forge}
	in := harness.PromptInput{Mode: "implement", Ref: prep.ref, RunOrdinal: 1}
	if _, err := prepareApprovedContext(t.Context(), opts, &in, 1); err == nil {
		t.Fatal("unapproved story reached Implement")
	}
	feature, err := o.DB.GetManagedFeature(t.Context(), o.Parent.String())
	mustProgress(t, err)
	revisions, err := readScopeForApproval(t.Context(), opts, prep.ref, feature)
	mustProgress(t, err)
	mustProgress(t, o.DB.SetManagedFeatureReady(t.Context(), o.Parent.String(), 1, true))
	mustProgress(t, o.DB.ApproveManagedStories(t.Context(), o.Parent.String(), 1, revisions))
	feature.State = "implementing"
	mustProgress(t, o.DB.CompareManagedFeature(t.Context(), feature, "freezing"))

	forge.issues[0].Body = strings.Replace(forge.issues[0].Body, "String must be x", "String must be y", 1)
	note, err := prepareApprovedContext(t.Context(), opts, &in, 1)
	mustProgress(t, err)
	story := in.ApprovedStories.Stories[0]
	if !strings.Contains(story.Body, "AC-001: String must be y") || story.Revision != planbrief.StoryHash(story.Title, story.Body) || !strings.Contains(note, "as edited in the tracker") {
		t.Fatalf("Implement did not get the edited text: %q %q", story.Body, note)
	}

}
