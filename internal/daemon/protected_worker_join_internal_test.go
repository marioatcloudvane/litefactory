package daemon

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

func TestProtectedTicketPollingWorkerJoinsReservationPool(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		guarded, staleSlot, handoff bool
	}{
		{name: "ticket polling"},
		{name: "scheduled or continuation", guarded: true},
		{name: "stopped-result stale slot", guarded: true, staleSlot: true},
		{name: "ticket polling after shared handoff", handoff: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{pool: newPool(5), coordinator: newPool(1)}
			if !d.pool.acquire(5) {
				t.Fatal("fill shared capacity")
			}
			reservation, reason := d.reserveInput()
			if reservation == nil {
				t.Fatal(reason)
			}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			// offer, schedules and continuations attach capacity without setting
			// task.slot. Stopped-result repair can carry a stale shared slot.
			worker := &task{session: store.Session{ID: 1}, capacity: reservation, log: logger, workerLog: logger}
			if tc.staleSlot {
				worker.slot = d.pool
			}
			if !d.inflight.enter(1) {
				t.Fatal("enter session")
			}
			body := func(ctx context.Context) {
				if tc.handoff {
					d.pool.release(5)
					if ok, err := reservation.ReplaceProtected(ctx, 5, false); !ok || err != nil {
						t.Fatalf("handoff: %v %v", ok, err)
					}
				}
			}
			var panicValue any
			func() {
				defer func() { panicValue = recover() }()
				if tc.guarded {
					d.runGuardedWorker(t.Context(), worker, body)
				} else {
					d.runTicketPollingWorker(t.Context(), worker, body)
				}
			}()
			if panicValue != nil {
				t.Fatalf("protected worker cleanup panicked: %v", panicValue)
			}
			if !tc.handoff {
				d.pool.release(5)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := d.Quiesce(ctx); err != nil {
				t.Fatalf("worker join leaked: %v", err)
			}
			for _, p := range []*pool{d.pool, d.coordinator} {
				if used, _ := p.capacity(); used != 0 {
					t.Fatalf("capacity leaked: %d", used)
				}
			}
			if !d.inflight.enter(1) {
				t.Fatal("session ownership leaked")
			}
			d.inflight.leave(1)
		})
	}
}
