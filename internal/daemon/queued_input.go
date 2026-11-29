package daemon

import (
	"sync"
	"time"
)

// queuedInputRecheck bounds how long a queued owner comment is held without a
// change in its workflow: the same hourly safety net an idle owner wait gets.
const queuedInputRecheck = time.Hour

// queuedInput holds a session whose owner comment was deliberately queued until
// the workflow asks its next question (#1550). The comment stays unconsumed and
// the session keeps its backlog flag, but a re-offer is skipped, with no slot
// and no issue read, while the workflow state the reply admission depends on is
// unchanged and nothing new reached the issue.
type queuedInput struct {
	mu    sync.Mutex
	items map[int64]queuedInputHold
}

type queuedInputHold struct {
	state string
	// updated is the issue's forge update time when the comment was queued.
	updated time.Time
	until   time.Time
}

func (q *queuedInput) hold(sessionID int64, state string, updated, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.items == nil {
		q.items = make(map[int64]queuedInputHold)
	}
	q.items[sessionID] = queuedInputHold{state: state, updated: updated, until: at.Add(queuedInputRecheck)}
}

func (q *queuedInput) clear(sessionID int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.items, sessionID)
}

// held reports the hold of a session, if it is still in time.
func (q *queuedInput) held(sessionID int64, at time.Time) (queuedInputHold, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	h, ok := q.items[sessionID]
	if !ok {
		return h, false
	}
	if !at.Before(h.until) {
		delete(q.items, sessionID)
		return h, false
	}
	return h, true
}
