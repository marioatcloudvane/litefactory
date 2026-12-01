package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/turn"
)

type queuedQuestionRecorder struct {
	Reporter
	posted []int
}

func (r *queuedQuestionRecorder) ReportQueuedQuestion(_ context.Context, _ naming.Ref, _, _ int64, _ turn.QuestionQueue, index int) (turn.Posted, error) {
	r.posted = append(r.posted, index)
	return turn.Posted{}, nil
}

// askThreeQuestions publishes a Research question whose agent prepared three
// questions in one run.
func askThreeQuestions(t *testing.T, f *researchRecoveryFixture) {
	t.Helper()
	ctx := t.Context()
	researchRecoveryCheck(t, f.db.CompleteGraphNodeAttempt(ctx, f.attempt.ID, store.GraphCompletion{Status: store.GraphSucceeded, Outcome: "success", FinishedAt: f.at, Outputs: []store.GraphOutput{{Kind: store.GraphOutputJSON, Payload: []byte(`{"response":"ask"}`)}}}))
	candidate := `{"outcome":"incomplete","reason":"r","questions":[{"id":"q1","audience":"business","text":"One?"},{"id":"q2","audience":"business","text":"Two?"},{"id":"q3","audience":"technical","text":"Three?"}]}`
	researchRecoveryCheck(t, f.db.RetainGraphComment(ctx, store.GraphCommentIntent{Key: "original-operation", InstanceID: f.instance.ID, SourceAttemptID: f.attempt.ID, Node: "ask", Kind: "question", Candidate: []byte(candidate)}))
	_, err := f.db.EnsureReportDelivery(ctx, store.ReportDelivery{Key: "original-operation", SessionID: f.session.ID, RunID: f.run.ID, TriggerID: 20, Task: f.session.TaskRef, Destination: "acme/research#342", TriggerNamespace: "issue-comment", Purpose: "research-question", BotUserID: 99, Body: "Question 1", Marker: "original-operation"})
	researchRecoveryCheck(t, err)
	publishResearchQuestion(t, f)
}

// Each answer to a prepared question posts the next one and runs nothing;
// the last answer is claimed once, with every answer, for one agent run.
func TestQueuedQuestionsAnswerPostsNextAndLastAnswerRunsOnce(t *testing.T) {
	f := newResearchRecoveryFixture(t)
	askThreeQuestions(t, f)
	d, task := researchClaimDaemon(t, f)
	recorder := &queuedQuestionRecorder{}
	d.reporter = recorder
	task.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	at := f.at
	first := turn.Trigger{CommentID: 100, AuthorID: 7, Body: "answer one", CreatedAt: at}
	task.queue = []github.Comment{{ID: 100, Author: github.User{ID: 7}, Body: "answer one", CreatedAt: at}}

	waitOpen := func(step string) {
		t.Helper()
		wait, err := f.db.GetGraphOwnerWait(t.Context(), f.instance.ID)
		researchRecoveryCheck(t, err)
		if wait.State != "waiting" || wait.ReplyID != 0 {
			t.Fatalf("%s: answer was claimed early: %+v", step, wait)
		}
		attempts, err := f.db.ListGraphNodeAttempts(t.Context(), f.instance.ID)
		researchRecoveryCheck(t, err)
		if len(attempts) != 1 {
			t.Fatalf("%s: an agent attempt was allocated: %+v", step, attempts)
		}
	}

	if err := claimErr(d.claimGraphReply(t.Context(), task, first, "research")); !errors.Is(err, store.ErrGraphOwnerWait) {
		t.Fatalf("first answer error = %v, want the answer queued", err)
	}
	if len(recorder.posted) != 1 || recorder.posted[0] != 1 {
		t.Fatalf("posted = %v, want question 2 (index 1)", recorder.posted)
	}
	waitOpen("first answer")

	task.queue = append(task.queue,
		github.Comment{ID: 102, Author: github.User{ID: 99}, Body: "Question 2", CreatedAt: at.Add(time.Second)},
		github.Comment{ID: 103, Author: github.User{ID: 7}, Body: "answer two", CreatedAt: at.Add(2 * time.Second)})
	if err := claimErr(d.claimGraphReply(t.Context(), task, first, "research")); !errors.Is(err, store.ErrGraphOwnerWait) {
		t.Fatalf("second answer error = %v, want the answer queued", err)
	}
	if len(recorder.posted) != 2 || recorder.posted[1] != 2 {
		t.Fatalf("posted = %v, want question 3 (index 2) next", recorder.posted)
	}
	waitOpen("second answer")

	task.queue = append(task.queue,
		github.Comment{ID: 104, Author: github.User{ID: 99}, Body: "Question 3", CreatedAt: at.Add(3 * time.Second)},
		github.Comment{ID: 105, Author: github.User{ID: 7}, Body: "answer three", CreatedAt: at.Add(4 * time.Second)})
	got, err := d.claimGraphReply(t.Context(), task, first, "research")
	researchRecoveryCheck(t, err)
	if len(recorder.posted) != 2 {
		t.Fatalf("last answer posted another question: %v", recorder.posted)
	}
	for _, answer := range []string{"answer one", "answer two", "answer three"} {
		if !strings.Contains(got.Body, answer) {
			t.Fatalf("claimed body lacks %q: %q", answer, got.Body)
		}
	}
	if strings.Contains(got.Body, "Question 2") || got.CommentID != 105 {
		t.Fatalf("claimed batch = %d %q", got.CommentID, got.Body)
	}
	wait, err := f.db.GetGraphOwnerWait(t.Context(), f.instance.ID)
	researchRecoveryCheck(t, err)
	if wait.State != "claimed" || wait.ReplyID != 105 || wait.ReplyBody != got.Body {
		t.Fatalf("all answers not claimed once: %+v", wait)
	}
}

// `proceed` ends the questions early: the answers so far are claimed at once.
func TestQueuedQuestionsProceedRunsWithAnswersSoFar(t *testing.T) {
	f := newResearchRecoveryFixture(t)
	askThreeQuestions(t, f)
	d, task := researchClaimDaemon(t, f)
	recorder := &queuedQuestionRecorder{}
	d.reporter = recorder
	task.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	at := f.at
	first := turn.Trigger{CommentID: 100, AuthorID: 7, Body: "answer one", CreatedAt: at}
	task.queue = []github.Comment{
		{ID: 100, Author: github.User{ID: 7}, Body: "answer one", CreatedAt: at},
		{ID: 101, Author: github.User{ID: 99}, Body: "Question 2", CreatedAt: at.Add(time.Second)},
		{ID: 103, Author: github.User{ID: 7}, Body: "proceed", CreatedAt: at.Add(2 * time.Second)},
	}
	got, err := d.claimGraphReply(t.Context(), task, first, "research")
	researchRecoveryCheck(t, err)
	if len(recorder.posted) != 0 || got.CommentID != 103 || !strings.Contains(got.Body, "answer one") || !strings.Contains(got.Body, "proceed") {
		t.Fatalf("proceed did not claim the answers so far: posted=%v batch=%d %q", recorder.posted, got.CommentID, got.Body)
	}
}
