package daemon_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
)

// doctorTurns counts the Doctor turns the fixture's executor received.
func doctorTurns(f *fixture) (n int, body string) {
	for _, req := range f.turns.calls() {
		if req.Mode == agent.ModeDoctor {
			n++
			body = req.Trigger.Body
		}
	}
	return n, body
}

// A /doctor written after an owner comment that is queued behind a wedged
// owner wait still starts the Doctor (#1567). The queued comment ahead of it
// stays queued and unconsumed, and the Doctor starts once, not on every tick.
func TestDoctorStartsBehindQueuedOwnerComment(t *testing.T) {
	b := newBetweenQuestions(t)
	f := b.f
	b.shapeAsks(t)
	f.forge.addComment(testIssue, betweenGenuineReply, owner(), "Yes, cover the readiness probe too")
	for range 6 {
		if _, ran := turnFor(f, betweenGenuineReply); ran {
			break
		}
		f.clock.advance(time.Minute)
		f.settle()
	}
	if _, ran := turnFor(f, betweenGenuineReply); !ran {
		t.Fatalf("genuine reply never reached a turn:\n%s", f.logs)
	}
	const queued, doctor = int64(150), int64(160)
	f.forge.addComment(testIssue, queued, owner(), "Any progress?")
	for range 3 {
		f.clock.advance(time.Minute)
		f.settle()
	}
	f.forge.addComment(testIssue, doctor, owner(), "/doctor please look at why this is stuck")
	for range 6 {
		f.clock.advance(time.Minute)
		f.settle()
	}
	n, body := doctorTurns(f)
	if n == 0 {
		t.Fatalf("/doctor behind a queued owner comment never started the Doctor\nlogs:\n%s", f.logs)
	}
	if n != 1 {
		t.Fatalf("the Doctor started %d times, want once", n)
	}
	if !strings.Contains(body, "why this is stuck") {
		t.Fatalf("Doctor turn body = %q, want the /doctor comment", body)
	}
	if _, ran := turnFor(f, queued); ran {
		t.Fatal("the queued comment started a separate agent")
	}
	if wm := f.watermark(); wm >= queued {
		t.Fatalf("the held comment was consumed by the Doctor start: watermark=%d", wm)
	}
}
