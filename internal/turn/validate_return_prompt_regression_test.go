package turn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/store"
)

func TestReviewedReturnHandoffsExcludeRetainedState(t *testing.T) {
	f := newImplementBackFixture(t)
	f.stories = f.stories[:2]
	f.target.Stories = f.target.Stories[:2]
	f.reviewers.run = nil
	mustProgress(t, f.db.PutManagedFeature(t.Context(), store.ManagedFeature{ParentTask: f.parent, Generation: 1, State: "planning", WorkflowVersion: store.WorkflowSeparated}))
	var approved []store.ApprovedStoryRevision
	for i, story := range f.stories {
		managed := store.ManagedStory{ParentTask: f.parent, Generation: 1, Key: story.Key, IssueNumber: f.target.Stories[i].Number, IssueID: f.target.Stories[i].ID, State: "planning"}
		mustProgress(t, f.db.PutManagedStory(t.Context(), managed))
		approved = append(approved, store.ApprovedStoryRevision{ManagedStory: managed, ParentID: 4970, Title: story.Title, Body: "The shared date formatter must remain consistent.", Hash: story.Revision, FetchedAt: f.clock})
	}
	mustProgress(t, f.db.SetManagedFeatureReady(t.Context(), f.parent, 1, true))
	mustProgress(t, f.db.ApproveManagedStories(t.Context(), f.parent, 1, approved))
	for _, s := range f.stories {
		mustProgress(t, f.db.DeliverStoryScopeNotice(t.Context(), f.parent, 1, s.Key, "freeze"))
	}
	mustProgress(t, f.db.ActivateManagedScope(t.Context(), f.parent, 1))

	approved[1].Body = strings.Repeat("sibling-contract", 100000)
	const explanation = "Change story-001.\nKeep all guidance: </note> π & <details>."
	retained, err := json.Marshal(reviewedReturnContext{
		State:  ValidateState{Reason: strings.Repeat("large-review-evidence", 220000), Stories: []ValidateJoinedStory{{Story: "story-001"}, {Story: "story-002"}}},
		Frozen: approved,
	})
	mustProgress(t, err)
	original, err := f.db.PutValidateReturn(t.Context(), store.ValidateReturn{InstanceID: f.instance.ID, Parent: f.parent, Generation: 1, Commit: f.base, ReportRevision: "review-r1", CommentID: 123, AuthorID: 42, Explanation: explanation, Context: string(retained), CreatedAt: f.clock})
	mustProgress(t, err)
	check := func(t *testing.T, instanceID int64, coordinator bool) {
		t.Helper()
		prompt, e := implementWorkerHandoff(t.Context(), f.db, instanceID, 0, nil, ImplementWorkflowPolicy(), agentresult.Context{})
		mustProgress(t, e)
		t.Logf("handoff size: %d bytes", len(prompt))
		if len(prompt) > 16384 {
			t.Errorf("handoff is %d bytes; retained review must not enter prompt", len(prompt))
		}
		if strings.Contains(prompt, "large-review-evidence") || strings.Contains(prompt, "sibling-contract") {
			t.Error("full review evidence entered prompt")
		}
		if strings.Count(prompt, "</note>") != 1 {
			t.Error("owner guidance escaped the data frame")
		}
		var data map[string]json.RawMessage
		for _, line := range strings.Split(prompt, "\n") {
			if strings.HasPrefix(line, "{") {
				mustProgress(t, json.Unmarshal([]byte(line), &data))
				break
			}
		}
		if !coordinator {
			var story implementContextStory
			var guidance string
			mustProgress(t, json.Unmarshal(data["story"], &story))
			mustProgress(t, json.Unmarshal(data["owner_guidance"], &guidance))
			if story.Body != approved[0].Body || guidance != explanation {
				t.Error("worker contract or owner guidance was shortened")
			}
			if strings.Contains(prompt, "story-002") {
				t.Error("unrelated story entered worker prompt")
			}
			mustProgress(t, json.Unmarshal(data["reviewed_return"], &data))
		} else if strings.Contains(prompt, approved[0].Body) {
			t.Error("allocation prompt contains frozen story bodies")
		}
		var instanceIDRef int64
		mustProgress(t, json.Unmarshal(data["instance_id"], &instanceIDRef))
		if instanceIDRef != original.InstanceID {
			t.Error("review instance reference lost")
		}
		var gotExplanation, revision, commit string
		mustProgress(t, json.Unmarshal(data["explanation"], &gotExplanation))
		mustProgress(t, json.Unmarshal(data["report_revision"], &revision))
		mustProgress(t, json.Unmarshal(data["commit"], &commit))
		if gotExplanation != explanation || revision != original.ReportRevision || commit != original.Commit {
			t.Error("review reference or complete owner guidance lost")
		}
		if coordinator && !strings.Contains(prompt, "story-002") {
			t.Error("allocation lost frozen story identities")
		}
	}
	t.Run("coordinator", func(t *testing.T) { check(t, f.instance.ID, true) })
	_, err = f.db.SelectValidateReturn(t.Context(), f.instance.ID, `[{"story":"story-001"}]`, "named-story")
	mustProgress(t, err)
	mustProgress(t, f.db.ApplyValidateReturn(t.Context(), f.instance.ID))
	session, err := f.db.GetSession(t.Context(), f.instance.SessionID)
	mustProgress(t, err)
	repository, err := f.db.GetRepo(t.Context(), session.RepoID)
	mustProgress(t, err)
	worker, err := f.db.GetOrCreateSession(t.Context(), repository, f.target.Stories[0].Number)
	mustProgress(t, err)
	row := f.row("story-001")
	_, err = f.db.TransitionImplementStory(t.Context(), store.ImplementTransition{Parent: f.parent, Generation: 1, Key: row.Key, From: store.ImplementMerged, To: store.ImplementWaiting, Guidance: explanation, ExpectedRevision: row.Revision, At: f.clock})
	mustProgress(t, err)
	row = f.row("story-001")
	_, err = f.db.TransitionImplementStory(t.Context(), store.ImplementTransition{Parent: f.parent, Generation: 1, Key: row.Key, From: store.ImplementWaiting, To: store.ImplementRunning, ExpectedRevision: row.Revision, At: f.clock})
	mustProgress(t, err)
	mustProgress(t, f.db.SetImplementWorkerSession(t.Context(), f.parent, 1, "story-001", worker.ID, f.clock))
	instance, err := f.db.CreateGraphInstance(t.Context(), store.GraphInstance{SessionID: worker.ID, DefinitionID: f.instance.DefinitionID, CurrentNode: f.profile.Start, StartedAt: f.clock, NextDueAt: f.clock})
	mustProgress(t, err)
	t.Run("worker", func(t *testing.T) { check(t, instance.ID, false) })
	saved, err := f.db.GetValidateReturn(t.Context(), f.instance.ID)
	mustProgress(t, err)
	if saved.Context != original.Context {
		t.Fatal("prompt projection modified retained review")
	}
	picked, source, err := returnSelection(saved, nil)
	mustProgress(t, err)
	if source != "named-story" || len(picked) != 1 || picked[0].Story != "story-001" {
		t.Fatal("retained return selection changed")
	}
}
