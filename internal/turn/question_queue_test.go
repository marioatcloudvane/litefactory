package turn

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
)

func TestQueuedQuestionNext(t *testing.T) {
	q := QuestionQueue{Key: "k", Questions: []agentresult.Question{{ID: "q1"}, {ID: "q2"}, {ID: "q3"}}}
	for _, tc := range []struct {
		answers []string
		next    int
		run     bool
	}{
		{nil, 0, false},
		{[]string{"a"}, 1, false},
		{[]string{"a", "b"}, 2, false},
		{[]string{"a", "b", "c"}, 0, true},
		{[]string{"a", "Proceed."}, 0, true},
		{[]string{"continue"}, 0, true},
		{[]string{"proceed with option b please", "x"}, 2, false},
	} {
		next, run := QueuedQuestionNext(q, tc.answers)
		if next != tc.next || run != tc.run {
			t.Errorf("QueuedQuestionNext(%q) = %d,%t, want %d,%t", tc.answers, next, run, tc.next, tc.run)
		}
	}
}

func TestFirstQueuedQuestionShowsOneOfMany(t *testing.T) {
	one := []agentresult.Question{{ID: "q1"}}
	if shown, note := firstQueuedQuestion(one); len(shown) != 1 || note != "" {
		t.Fatalf("single question changed: %v %q", shown, note)
	}
	many := []agentresult.Question{{ID: "q1"}, {ID: "q2"}}
	if shown, note := firstQueuedQuestion(many); len(shown) != 1 || shown[0].ID != "q1" || note == "" {
		t.Fatalf("first of many = %v %q", shown, note)
	}
}

// A story question keeps its ordered list with the retained publication, and
// the story's wait finds it there: no agent result is read again.
func TestPlanQuestionQueueReadsRetainedPublication(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	repo, err := db.UpsertRepo(ctx, store.Repo{Path: t.TempDir(), Forge: store.ForgeGitHub, Owner: "acme", Name: "plan", RemoteURL: "git@github.com:acme/plan.git", BaseBranch: "main", FeaturePrefix: "lf", WorktreeRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session, err := db.GetOrCreateSession(ctx, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "builtin", Mode: "plan", ProfileVersion: 1, Path: "plan.dot", Digest: strings.Repeat("b", 64), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := db.CreateGraphInstance(ctx, store.GraphInstance{SessionID: session.ID, DefinitionID: definition.ID, CurrentNode: "technical_agent", StartedAt: at, NextDueAt: at})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := db.StartGraphNodeAttempt(ctx, store.GraphAttemptStart{InstanceID: instance.ID, Node: "technical_agent", StartedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CompleteGraphNodeAttempt(ctx, attempt.ID, store.GraphCompletion{Status: store.GraphSucceeded, Outcome: "success", FinishedAt: at}); err != nil {
		t.Fatal(err)
	}
	questions := []agentresult.Question{{ID: "q1", Text: "Reuse?"}, {ID: "q2", Text: "Extend?"}}
	raw, err := json.Marshal(planPublication{Intent: store.ReportDelivery{Key: "k"}, Text: "Working picture", Questions: questions})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.RetainGraphComment(ctx, store.GraphCommentIntent{Key: "k", InstanceID: instance.ID, SourceAttemptID: attempt.ID, Node: "technical_ask", Kind: "final", Candidate: raw}); err != nil {
		t.Fatal(err)
	}
	wait := &planbrief.PlanWait{ID: fmt.Sprintf("plan-review:%d:%d:technical_ask", instance.ID, attempt.ID), Kind: "question"}
	queue, ok, err := PlanQuestionQueue(ctx, db, wait)
	if err != nil || !ok || queue.Key != wait.ID || len(queue.Questions) != 2 || queue.Questions[1].ID != "q2" {
		t.Fatalf("queue = %+v %t %v", queue, ok, err)
	}
	review := *wait
	review.Kind = "review"
	if _, ok, err = PlanQuestionQueue(ctx, db, &review); err != nil || ok {
		t.Fatalf("a review was queued: %t %v", ok, err)
	}
}
