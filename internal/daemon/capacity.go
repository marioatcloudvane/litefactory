package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/turn"
)

// reserveSession keeps legacy work at one slot and resolves retained graph
// work from its pinned current node. It never consumes a dispatch or attempt.
func (d *Daemon) reserveSession(ctx context.Context, sessionID int64) (*stepReservation, string, error) {
	cost := 1
	node := "legacy"
	workflow := "legacy"
	eligible := false
	if d.db != nil {
		instance, err := d.db.LatestSessionGraphInstance(ctx, sessionID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, "", err
		}
		if err == nil && instance.Status == store.GraphRunning {
			node = instance.CurrentNode
			definition, definitionErr := d.db.GetGraphDefinition(ctx, instance.DefinitionID)
			if definitionErr != nil {
				return nil, "", definitionErr
			}
			workflow = definition.Workflow
			if workflow == "" {
				workflow = definition.Mode
			}
			cost, err = turn.GraphDispatchSlotCost(ctx, d.db, store.GraphDispatch{InstanceID: instance.ID, Node: node, SessionID: sessionID})
			if err != nil {
				return nil, "", err
			}
			eligible, err = turn.GraphDispatchUsesProtectedSlot(ctx, d.db, store.GraphDispatch{InstanceID: instance.ID, Node: node, SessionID: sessionID})
			if err != nil {
				return nil, "", err
			}
		}
	}
	reservation := d.reserveCost(cost, eligible)
	if reservation == nil {
		used, total := d.pool.capacity()
		return nil, fmt.Sprintf("%s: pool=shared workflow=%s session=%d node=%s requested=%d used=%d available=%d total=%d", slotDeferral(cost, total), workflow, sessionID, node, cost, used, total-used, total), nil
	}
	reservation.join = reservation.pool
	reservation.join.wg.Add(1)
	return reservation, "", nil
}

// reserveCost keeps heavy work on the shared pool and lends the one protected
// lane only to classified unit-cost work. It does not register a worker join.
func (d *Daemon) reserveCost(cost int, eligible bool) *stepReservation {
	p := d.pool
	if !p.acquire(cost) {
		if !eligible || cost != 1 || d.coordinator == nil || !d.coordinator.acquire(cost) {
			return nil
		}
		p = d.coordinator
	}
	return &stepReservation{pool: p, cost: cost, shared: d.pool, protected: d.coordinator, allowProtected: eligible}
}

// abandon discharges both reservation and join when no worker was launched.
func (r *stepReservation) abandon() {
	r.Release()
	join := r.join
	if join == nil {
		join = r.pool
	}
	join.wg.Done()
}

// reserveInput admits observation and input classification. A graph driver
// replaces this unit reservation with its authoritative pinned cost before
// preparation or execution; controls and closure observations need no graph.
func (d *Daemon) reserveInput() (*stepReservation, string) {
	reservation := d.reserveCost(1, true)
	if reservation == nil {
		used, total := d.pool.capacity()
		return nil, fmt.Sprintf("temporary capacity deferral: pool=shared workflow=input node=observe requested=1 used=%d available=%d total=%d", used, total-used, total)
	}
	reservation.join = reservation.pool
	reservation.join.wg.Add(1)
	return reservation, ""
}

// slotDeferral names a refused admission plainly.
func slotDeferral(cost, total int) string {
	if cost > total {
		return "impossible capacity fit"
	}
	return "temporary capacity deferral"
}
