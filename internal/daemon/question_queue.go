package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/turn"
)

// errQueuedQuestionPosted holds the owner's answers so far: the agent prepared
// more questions, the next one is posted, and the answers wait unconsumed for
// the rest. It is a queued reply, not a failure ([ownerInputQueued]).
var errQueuedQuestionPosted = fmt.Errorf("%w: the next prepared question is posted and the answers wait for it", store.ErrGraphOwnerWait)

type queuedQuestionReporter interface {
	ReportQueuedQuestion(context.Context, naming.Ref, int64, int64, turn.QuestionQueue, int) (turn.Posted, error)
}

// postQueuedQuestion posts the next question of q unless the owner's answers
// (members, one per question, oldest first) finish it. It reports whether the
// answers must keep waiting; when it reports false the caller resumes the
// agent once with every answer. No agent runs here.
func (d *Daemon) postQueuedQuestion(ctx context.Context, t *task, q turn.QuestionQueue, members []github.Comment) (bool, error) {
	if len(members) == 0 {
		return false, nil
	}
	answers := make([]string, len(members))
	for i, m := range members {
		answers[i] = m.Body
	}
	next, run := turn.QueuedQuestionNext(q, answers)
	if run {
		return false, nil
	}
	reporter, ok := d.reporter.(queuedQuestionReporter)
	if !ok {
		return false, nil
	}
	if _, err := reporter.ReportQueuedQuestion(ctx, t.ref, t.session.ID, members[len(members)-1].ID, q, next); err != nil {
		return true, &recoveryPending{err}
	}
	t.log.InfoContext(ctx, "owner answered a prepared question; posted the next one without an agent run",
		slog.Int("answers", len(answers)), slog.Int("questions", len(q.Questions)))
	return true, nil
}
