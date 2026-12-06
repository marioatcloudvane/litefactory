package turn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/harness"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
)

// prepareApprovedContext gates Implement on approval and gives it the story
// text as it stands in the tracker. The returned note is added to the report.
func prepareApprovedContext(ctx context.Context, opts Options, in *harness.PromptInput, runID int64) (string, error) {
	if in.Mode == "validate" {
		return "", prepareValidationContext(ctx, opts, in)
	}
	if in.Mode != "implement" {
		return "", nil
	}
	feature, err := opts.DB.GetManagedFeature(ctx, in.Ref.String())
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if feature.State != "implementing" {
		return "", fmt.Errorf("managed stories are not approved for implementation")
	}
	note, err := adoptTrackerStories(ctx, opts, in.Ref, feature)
	if err != nil {
		return "", err
	}
	revisions, err := opts.DB.ListApprovedStoryRevisions(ctx, feature.ParentTask, feature.Generation)
	if err != nil {
		return "", fmt.Errorf("read approved stories: %w", err)
	}
	bundle := &agent.ApprovedBundle{WorkflowVersion: feature.WorkflowVersion, ParentTitle: in.IssueTitle, ParentBody: in.IssueBody, Parent: feature.ParentTask, RunID: runID, RunOrdinal: in.RunOrdinal, Generation: feature.Generation}
	for _, r := range revisions {
		display, err := lookupTicketDisplay(ctx, opts.SubIssueCreator, in.Ref, r.IssueNumber)
		if err != nil {
			return "", err
		}
		bundle.Stories = append(bundle.Stories, agent.ApprovedStory{EngineeringComplete: r.EngineeringComplete, State: r.State, Key: r.Key, IssueNumber: r.IssueNumber, IssueID: r.IssueID, ParentID: r.ParentID, Source: display.URL, Title: r.Title, Body: r.Body, Revision: r.Hash, FetchedAt: r.FetchedAt.UTC().Format(time.RFC3339Nano), Dependencies: slices.Clone(r.Dependencies)})
	}
	selected := 0
	for _, story := range bundle.Stories {
		if story.State != "completed" && !story.EngineeringComplete {
			selected++
		}
	}
	if selected == 0 {
		if len(bundle.Stories) == 0 {
			return "", fmt.Errorf("managed implementation has no approved stories; no agent was launched")
		}
		// Completed children do not imply that the parent's aggregate checks or
		// save succeeded. A read-only aggregate attempt can recover that work
		// without selecting those children for implementation again.
		bundle.ParentRecovery = true
	}
	all, err := opts.DB.ListManagedStories(ctx, feature.ParentTask, feature.Generation)
	if err != nil {
		return "", fmt.Errorf("read completed dependency identities: %w", err)
	}
	for _, story := range all {
		if story.State == "completed" || story.EngineeringComplete {
			bundle.CompletedDependencies = append(bundle.CompletedDependencies, agent.CompletedStory{Key: story.Key, IssueNumber: story.IssueNumber, IssueID: story.IssueID})
		}
	}
	if opts.StoryProgress != nil && !bundle.ParentRecovery {
		bundle.EventDirectory = fmt.Sprintf("%s/%d", agent.StoryEventsDirectory, runID)
	}
	in.ApprovedStories = bundle.Clone()
	return note, nil
}

// adoptTrackerStories overwrites each unfinished story's approved text with the
// tracker's current text. Approval is the gate; it does not freeze the text.
// Engineering-complete and completed stories keep the text they were built
// against. A tracker that cannot be read leaves the last adopted text in place
// and says so in the returned note; it never blocks the run.
func adoptTrackerStories(ctx context.Context, opts Options, ref naming.Ref, feature store.ManagedFeature) (string, error) {
	revisions, err := opts.DB.ListApprovedStoryRevisions(ctx, feature.ParentTask, feature.Generation)
	if err != nil {
		return "", fmt.Errorf("read approved stories: %w", err)
	}
	forge, _ := opts.SubIssueCreator.(PlanForge)
	var notes []string
	for _, r := range revisions {
		if r.State == "completed" || r.State == "verified" || r.EngineeringComplete {
			continue
		}
		kept := fmt.Sprintf("this run uses the text adopted at %s", r.FetchedAt.UTC().Format(time.RFC3339))
		if forge == nil {
			notes = append(notes, fmt.Sprintf("Story %s: the tracker is not available; %s.", r.Key, kept))
			continue
		}
		live, err := forge.GetIssue(ctx, github.RepoFromRef(ref), r.IssueNumber)
		if err != nil {
			notes = append(notes, fmt.Sprintf("Story %s could not be read from the tracker (%v); %s.", r.Key, err, kept))
			continue
		}
		// Identity and parent are checked before each attempt.
		if live.ID != r.IssueID || planbrief.StoryHash(live.Title, live.Body) == r.Hash {
			continue
		}
		title, body, revision, err := trackerStoryText(ctx, opts.DB, r.ManagedStory, live)
		if err != nil {
			notes = append(notes, fmt.Sprintf("Story %s was edited in the tracker but the edit could not be read (%v); %s.", r.Key, err, kept))
			continue
		}
		if revision == r.Hash {
			continue
		}
		r.Title, r.Body, r.Hash, r.FetchedAt = title, body, revision, time.Now().UTC()
		if err := opts.DB.AdoptStoryRevision(ctx, r); err != nil {
			return "", err
		}
		notes = append(notes, fmt.Sprintf("Story %s uses the text as edited in the tracker (revision %s).", r.Key, revision))
	}
	return strings.Join(notes, "\n"), nil
}

// validateApprovedRelationships runs immediately before each attempt, including
// cold fallback. It blocks only a story that is no longer the same issue under
// this parent. Edited text is adopted at the start of the next run; a tracker
// that cannot be read does not block.
func validateApprovedRelationships(ctx context.Context, opts Options, prep *preparation) error {
	bundle := prep.promptInput.ApprovedStories
	if bundle == nil {
		return nil
	}
	forge, ok := opts.SubIssueCreator.(PlanForge)
	if !ok {
		return nil
	}
	repo := github.RepoFromRef(prep.ref)
	var faults []error
	for _, s := range bundle.Stories {
		live, err := forge.GetIssue(ctx, repo, s.IssueNumber)
		if err != nil {
			continue
		}
		parent, err := forge.GetParentIssue(ctx, repo, s.IssueNumber)
		if err != nil {
			faults = append(faults, fmt.Errorf("approved story %s is detached or its parent is unavailable: %w", s.Key, err))
			continue
		}
		if live.ID != s.IssueID || live.Number != s.IssueNumber || parent.ID != s.ParentID || parent.Number != prep.ref.Issue || (live.HTMLURL != "" && !strings.EqualFold(live.HTMLURL, s.Source)) {
			faults = append(faults, fmt.Errorf("approved story %s identity or parent changed; restore its relationship or explicitly replan", s.Key))
		}
	}
	return errors.Join(faults...)
}

// checkAttemptScope does not reload approval, so fallback retains this run's generation.
func checkAttemptScope(ctx context.Context, prep *preparation) error {
	if prep.validateScope == nil {
		return nil
	}
	if err := prep.validateScope(ctx); err != nil {
		return fmt.Errorf("approved story dispatch blocked: %w", err)
	}
	return nil
}
