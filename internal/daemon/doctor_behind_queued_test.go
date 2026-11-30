package daemon_test

import (
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
)

// A /doctor written after an owner comment that is queued behind a wedged
// owner wait still starts the Doctor (#1567). The queued comment ahead of it
// stays queued; it must not hold the Doctor request with it.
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
		if _, ran := turnFor(f, doctor); ran {
			break
		}
		f.clock.advance(time.Minute)
		f.settle()
	}
	mode, ran := turnFor(f, doctor)
	if !ran {
		t.Fatalf("/doctor behind a queued owner comment never started the Doctor\nlogs:\n%s", f.logs)
	}
	if mode != agent.ModeDoctor {
		t.Fatalf("/doctor ran in mode %q, want doctor", mode)
	}
	if _, ran := turnFor(f, queued); ran {
		t.Fatal("the queued comment started a separate agent")
	}
}
