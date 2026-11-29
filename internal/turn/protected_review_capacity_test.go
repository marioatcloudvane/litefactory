package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/graphexec"
)

type protectedReviewPool struct {
	*slotStoryPool
	lane *slotStoryPool
}

func (p *protectedReviewPool) TryAcquireReview(context.Context) (func(), bool, error) {
	return p.lane.acquire(1)
}

func (p *protectedReviewPool) ReviewCapacity() (int, int) {
	u, n := p.Capacity()
	v, m := p.lane.Capacity()
	return u + v, n + m
}

func TestProtectedReviewCapacityRunsWhileSharedPoolIsFull(t *testing.T) {
	f := newFlowFixture(t)
	f.stepTo("review")
	pool := &protectedReviewPool{slotStoryPool: &slotStoryPool{used: 5, total: 5}, lane: &slotStoryPool{total: 1}}
	f.b.Slots = pool
	handler := ValidateReviewActivity{b: f.b}
	node, ok := f.profile.Node("review")
	if !ok {
		t.Fatal("review node missing")
	}
	// A retained parent costing the full shared pool can still admit its
	// first reviewer on the additional lane. The old parent>=total guard
	// must use reviewer capacity, not only the five shared slots.
	node.Attrs["lf_slot_budget"] = "5"
	parent := &slotStoryParent{pool: pool.slotStoryPool}
	admitted, release, err := handler.admit(WithStepCapacity(t.Context(), parent), f.opts, ActivityRequest{InstanceID: f.instance.ID, Node: "review", Attrs: node.Attrs})
	delete(node.Attrs, "lf_slot_budget")
	if err != nil || !admitted || release == nil {
		t.Fatalf("protected reviewer admission: admitted=%v err=%v", admitted, err)
	}
	release()
	f.registry.handlers[graphexec.ValidateReviewAction] = handler
	for range 3 {
		if _, err := f.step(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(f.reviewers.roles(), ","); got != "acceptance,code,architecture" {
		t.Fatalf("reviewers while shared full: %s", got)
	}
	if used, total := pool.ReviewCapacity(); used != 5 || total != 6 {
		t.Fatalf("capacity leaked or shared work changed: %d/%d", used, total)
	}
}
