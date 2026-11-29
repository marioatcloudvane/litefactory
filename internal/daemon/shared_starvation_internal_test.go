package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// TestHeavyStepAllowsInputProgress captures the reported expectation: input
// observation can progress while a whole-pool step remains active.
func TestHeavyStepAllowsInputProgress(t *testing.T) {
	d := &Daemon{pool: newPool(5), coordinator: newPool(1)}
	heavy, reason := d.reserveInput()
	if heavy == nil {
		t.Fatalf("initial heavy admission: %s", reason)
	}
	t.Cleanup(heavy.abandon)
	if ok, err := heavy.Replace(t.Context(), 5); err != nil || !ok {
		t.Fatalf("heavy step admission: ok=%v err=%v", ok, err)
	}
	for tick := range 3 {
		small, reason := d.reserveInput()
		if small == nil {
			t.Errorf("tick %d: small input starved: %s", tick, reason)
			continue
		}
		small.abandon()
	}
	heavy.Release()
	small, reason := d.reserveInput()
	if small == nil {
		t.Fatalf("input still deferred after heavy release: %s", reason)
	}
	small.abandon()
}

func TestProtectedCapacityBoundAndHandoff(t *testing.T) {
	d := &Daemon{pool: newPool(5), coordinator: newPool(1)}
	if !d.pool.acquire(5) {
		t.Fatal("fill shared pool")
	}
	defer d.pool.release(5)
	r, reason := d.reserveInput()
	if r == nil {
		t.Fatal(reason)
	}
	defer r.abandon()
	if next, _ := d.reserveInput(); next != nil {
		next.abandon()
		t.Fatal("exceeded five shared plus one protected slot")
	}
	if ok, err := r.ReplaceProtected(t.Context(), 1, true); !ok || err != nil {
		t.Fatalf("Plan keeps its protected grant: %v %v", ok, err)
	}
	if ok, err := r.ReplaceProtected(t.Context(), 1, false); ok || err != nil {
		t.Fatalf("ineligible unit agent must defer: %v %v", ok, err)
	}
	if used, _ := d.coordinator.capacity(); used != 0 {
		t.Fatal("ineligible step retained protected capacity")
	}
	if ok, err := r.ReplaceProtected(t.Context(), 5, true); ok || err != nil {
		t.Fatalf("heavy step must not use protected capacity: %v %v", ok, err)
	}
	d.pool.release(5)
	if ok, err := r.ReplaceProtected(t.Context(), 5, false); !ok || err != nil {
		t.Fatalf("heavy step takes full shared cost: %v %v", ok, err)
	}
	if used, _ := d.pool.capacity(); used != 5 {
		t.Fatalf("heavy cost changed to %d", used)
	}
	r.Release()
	if !d.pool.acquire(5) {
		t.Fatal("restore shared reservation for cleanup")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := r.ReplaceProtected(ctx, 1, true); ok || err == nil {
		t.Fatalf("cancelled step acquired capacity: %v %v", ok, err)
	}
}

func TestProtectedReviewerSharesSingleLane(t *testing.T) {
	d := &Daemon{pool: newPool(5), coordinator: newPool(1)}
	if !d.pool.acquire(5) {
		t.Fatal("fill shared pool")
	}
	defer d.pool.release(5)
	slots := &runSlots{}
	slots.bind(d.pool)
	slots.bindProtected(d.coordinator)
	release, ok, err := slots.TryAcquireReview(t.Context())
	if !ok || err != nil {
		t.Fatalf("reviewer starved: %v %v", ok, err)
	}
	defer release()
	if input, _ := d.reserveInput(); input != nil {
		input.abandon()
		t.Fatal("reviewer and input used separate protected lanes")
	}
	if used, total := slots.ReviewCapacity(); used != 6 || total != 6 {
		t.Fatalf("review capacity=%d/%d", used, total)
	}
	release()
	release()
	if release, ok, err := slots.TryAcquireWeighted(t.Context(), 1); ok || err != nil {
		if release != nil {
			release()
		}
		t.Fatalf("ordinary nested work borrowed reviewer capacity: %v %v", ok, err)
	}
	input, reason := d.reserveInput()
	if input == nil {
		t.Fatal(reason)
	}
	input.abandon()
	d.coordinator.wait()
}

func protectedDispatch(t *testing.T, f *coordinatorSlotFixture, issue int, mode, node, graph string) store.GraphDispatch {
	t.Helper()
	ctx := t.Context()
	session, err := f.db.GetOrCreateSession(ctx, f.repo, issue)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "plan" {
		_, err = f.db.AdmitPlanWorkflowPath(ctx, session.ID, "graph")
	} else {
		_, err = f.db.AdmitWorkflowPath(ctx, session.ID, "graph")
	}
	if err != nil {
		t.Fatal(err)
	}
	pin, err := f.db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "test", Mode: mode, ProfileVersion: 1, Path: "test/" + mode + ".dot", Digest: fmt.Sprintf("%064d", issue)})
	if err != nil {
		t.Fatal(err)
	}
	files, err := json.Marshal(map[string][]byte{mode + ".dot": []byte(graph)})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := f.db.AdmitWorkflowLaunch(ctx, store.WorkflowLaunch{Mode: mode, SessionID: session.ID, TriggerID: int64(500 + issue), DefinitionID: pin.ID, Start: node, ContentDigest: strings.Repeat("c", 64), TopologyDigest: strings.Repeat("d", 64), Files: files})
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := f.db.ParkCapturedGraphInstanceAfter(ctx, admitted.Instance.ID, node, f.now, f.now, 0, admitted.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	return dispatch
}

func TestProtectedGraphAdmissionUsesPinnedCost(t *testing.T) {
	f := newCoordinatorSlotFixture(t)
	f.fillRunPool(t)
	for i, tc := range []struct {
		mode, action string
		cost         int
		want         bool
	}{
		{"plan", "lf_agent", 1, true},
		{"plan", "lf_plan_story", 1, true},
		{"validate", "lf_judge", 1, true},
		{"plan", "lf_agent", 5, false},
		{"validate", "lf_agent", 1, false},
		{"implement", "lf_agent", 1, false},
	} {
		dot := fmt.Sprintf(`digraph {team=test;mode=%s;profile_version=1;start=work;work [lf_action=%s,lf_outcomes=success,lf_slot_budget="%d"];}`, tc.mode, tc.action, tc.cost)
		dispatch := protectedDispatch(t, f, 500+i, tc.mode, "work", dot)
		r, _, err := f.d.graphStepSlot(t.Context(), dispatch)
		if err != nil || (r != nil) != tc.want {
			t.Fatalf("%+v: reservation=%v err=%v", tc, r, err)
		}
		if r != nil {
			r.Release()
		}
		r, _, err = f.d.reserveSession(t.Context(), dispatch.SessionID)
		if err != nil || (r != nil) != tc.want {
			t.Fatalf("continuation %+v: reservation=%v err=%v", tc, r, err)
		}
		if r != nil {
			r.abandon()
		}
	}
}

func TestProtectedPlanDispatchBehindHeavyBacklog(t *testing.T) {
	f := newCoordinatorSlotFixture(t)
	f.fillRunPool(t)
	f.stories(t, graphDispatchLimit, f.now.Add(-time.Hour))
	plan := protectedDispatch(t, f, 500, "plan", "work", `digraph {team=test;mode=plan;profile_version=1;start=work;work [lf_action=lf_agent,lf_outcomes=success];}`)
	var result TickResult
	if err := f.d.dispatchGraphSteps(t.Context(), map[int64]store.Repo{f.repo.ID: f.repo}, f.now, &result); err != nil {
		t.Fatal(err)
	}
	if result.Dispatched != 1 {
		t.Fatalf("Plan hidden behind heavy backlog: %+v", result)
	}
	select {
	case session := <-f.turn.started:
		if session != plan.SessionID {
			t.Fatalf("started %d, want Plan %d", session, plan.SessionID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("protected Plan did not start")
	}
	// Only the protected worker remains. Quiesce must still wait for it.
	for f.held > 0 {
		f.freeRunSlot(t)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := f.d.Quiesce(ctx); err == nil {
		t.Fatal("Quiesce returned before the protected Plan finished")
	}
	f.settle(t)
	if used, _ := f.d.coordinator.capacity(); used != 0 {
		t.Fatalf("protected Plan leaked %d slots", used)
	}
}
