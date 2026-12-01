package turn

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
)

// trackerStoryText returns a story as it currently stands in the tracker, in
// the form the factory implements it from. The tracker is the source of truth:
// a legacy story is used verbatim; a typed story has its criteria numbered by
// order and a stored copy kept for that revision so criterion IDs resolve.
func trackerStoryText(ctx context.Context, db *store.DB, story store.ManagedStory, issue github.Issue) (title, body, revision string, err error) {
	contract, err := db.GetGenerationContract(ctx, story.ParentTask, story.Generation)
	if errors.Is(err, store.ErrNotFound) || (err == nil && contract.ContentVersion != 2) {
		return issue.Title, issue.Body, planbrief.StoryHash(issue.Title, issue.Body), nil
	}
	if err != nil {
		return "", "", "", err
	}
	if _, err := db.GetSubmissionProjection(ctx, story.ParentTask, story.Generation, story.Key, planbrief.StoryHash(issue.Title, issue.Body)); err == nil {
		return issue.Title, issue.Body, planbrief.StoryHash(issue.Title, issue.Body), nil
	}
	typed, body, err := planbrief.ParseTrackerStory(story.Key, issue.Title, issue.Body)
	if err != nil {
		return "", "", "", err
	}
	content, err := json.Marshal(typed)
	if err != nil {
		return "", "", "", err
	}
	revision = planbrief.StoryHash(issue.Title, body)
	// Criteria are numbered by order, so no criterion history is kept for them.
	projection := store.SubmissionProjection{Parent: story.ParentTask, Generation: story.Generation, Story: story.Key, IssueID: issue.ID, Revision: revision, ContentVersion: 2, Title: issue.Title, Body: body, Content: content}
	if err := db.PutSubmissionProjection(ctx, projection); err != nil {
		return "", "", "", err
	}
	return issue.Title, body, revision, nil
}
