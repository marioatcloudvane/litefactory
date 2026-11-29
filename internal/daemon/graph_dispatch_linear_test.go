package daemon

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/ticket"
)

// #932 c3: a graph step owed to a Linear session whose ticket container differs
// from the code repository is observed at the retained ticket container, not
// deferred with a ticket identity conflict.
func TestGraphDispatchObservesLinearSessionAtItsTicketContainer(t *testing.T) {
	f, _, v, sub, q := linearObservationFixture(t)
	ctx := t.Context()
	db := f.d.db
	handoffLinearObservation(t, f, v, sub)
	seen := map[int64]*candidate{}
	linearWorkflowCheck(t, f.d.drainTicketObservations(ctx, map[int64]*repoQueue{v.RepoID: q}, seen))
	for _, c := range seen {
		if c.discoveryReservation != nil {
			c.discoveryReservation.finish()
		}
	}
	session, err := db.GetSessionByTicket(ctx, ticket.Identity{Provider: v.Provider, Origin: v.Origin, RemoteID: "parent-uuid"})
	linearWorkflowCheck(t, err)
	binding, err := db.GetSessionTicket(ctx, session.ID)
	linearWorkflowCheck(t, err)
	if code := q.repo.Owner + "/" + q.repo.Name; binding.Locator.Container == code {
		t.Fatalf("fixture ticket container %s equals the code repository", code)
	}
	definition, err := db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "core", Mode: "plan", ProfileVersion: 1, Path: "core/plan.dot", Digest: strings.Repeat("c", 64), CreatedAt: f.now})
	linearWorkflowCheck(t, err)
	_, err = db.AdmitPlanWorkflowPath(ctx, session.ID, "graph")
	linearWorkflowCheck(t, err)
	files, err := json.Marshal(map[string][]byte{"plan.dot": []byte(`digraph {team=core;mode=plan;profile_version=1;start=shape;shape[lf_action=lf_agent,lf_outcomes=success];}`)})
	linearWorkflowCheck(t, err)
	admitted, err := db.AdmitWorkflowLaunch(ctx, store.WorkflowLaunch{Mode: "plan", SessionID: session.ID, TriggerID: 22, DefinitionID: definition.ID, Start: "shape", ContentDigest: strings.Repeat("b", 64), TopologyDigest: strings.Repeat("c", 64), Files: files})
	instance := admitted.Instance
	linearWorkflowCheck(t, err)
	dispatch, err := db.ParkGraphInstance(ctx, instance.ID, "shape", f.now, f.now)
	linearWorkflowCheck(t, err)

	// The only run slot is taken, so a dispatch that passes observation stops
	// at the pool and stays pending without starting a worker.
	f.d.pool = newPool(1)
	if !f.d.pool.try() {
		t.Fatal("could not take the run slot")
	}
	defer f.d.pool.done()
	var result TickResult
	linearWorkflowCheck(t, f.d.dispatchGraphSteps(ctx, map[int64]store.Repo{q.repo.ID: q.repo}, f.now, &result))
	if logs := f.logs.String(); strings.Contains(logs, "graph step issue observation failed") {
		t.Fatalf("observation deferred:\n%s", logs)
	}
	if result.Deferred != 1 || result.Dispatched != 0 {
		t.Fatalf("the observed dispatch did not reach the run pool: %+v", result)
	}
	got, err := db.LatestGraphDispatch(ctx, instance.ID)
	linearWorkflowCheck(t, err)
	if got.ID != dispatch.ID || got.Status != "pending" {
		t.Fatalf("dispatch changed: %+v", got)
	}
}

// #1558: a due dispatch that the tick skips because its session's connection is
// held, or because another worker of this daemon holds its session, says so at
// INFO with the session and the dispatch. Neither skip may be silent: a stalled
// stage must be diagnosable from the daemon log alone.
func TestGraphDispatchSkipIsNeverSilent(t *testing.T) {
	for _, skip := range []string{"connection hold", "session busy"} {
		t.Run(skip, func(t *testing.T) {
			f, _, v, sub, q := linearObservationFixture(t)
			ctx := t.Context()
			db := f.d.db
			handoffLinearObservation(t, f, v, sub)
			seen := map[int64]*candidate{}
			linearWorkflowCheck(t, f.d.drainTicketObservations(ctx, map[int64]*repoQueue{v.RepoID: q}, seen))
			for _, c := range seen {
				if c.discoveryReservation != nil {
					c.discoveryReservation.finish()
				}
			}
			session, err := db.GetSessionByTicket(ctx, ticket.Identity{Provider: v.Provider, Origin: v.Origin, RemoteID: "parent-uuid"})
			linearWorkflowCheck(t, err)
			definition, err := db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "core", Mode: "plan", ProfileVersion: 1, Path: "core/plan.dot", Digest: strings.Repeat("c", 64), CreatedAt: f.now})
			linearWorkflowCheck(t, err)
			_, err = db.AdmitPlanWorkflowPath(ctx, session.ID, "graph")
			linearWorkflowCheck(t, err)
			files, err := json.Marshal(map[string][]byte{"plan.dot": []byte(`digraph {team=core;mode=plan;profile_version=1;start=shape;shape[lf_action=lf_agent,lf_outcomes=success];}`)})
			linearWorkflowCheck(t, err)
			admitted, err := db.AdmitWorkflowLaunch(ctx, store.WorkflowLaunch{Mode: "plan", SessionID: session.ID, TriggerID: 22, DefinitionID: definition.ID, Start: "shape", ContentDigest: strings.Repeat("b", 64), TopologyDigest: strings.Repeat("c", 64), Files: files})
			linearWorkflowCheck(t, err)
			dispatch, err := db.ParkGraphInstance(ctx, admitted.Instance.ID, "shape", f.now, f.now)
			linearWorkflowCheck(t, err)

			switch skip {
			case "connection hold":
				// The session's ticket connection backs off after a refusal; the
				// tick-wide hold does not see it, only this session's check does.
				snapshot, err := db.GetExecutionSnapshot(ctx, session.ID)
				linearWorkflowCheck(t, err)
				version, err := db.GetConnectionVersion(ctx, snapshot.TicketVersionID)
				linearWorkflowCheck(t, err)
				f.d.quotas.forVersion(version).backoff.fail(f.now, time.Hour)
			case "session busy":
				if !f.d.inflight.enter(session.ID) {
					t.Fatal("could not hold the session")
				}
				defer f.d.inflight.leave(session.ID)
			}
			f.logs.Reset()
			var result TickResult
			linearWorkflowCheck(t, f.d.dispatchGraphSteps(ctx, map[int64]store.Repo{q.repo.ID: q.repo}, f.now, &result))
			if result.Dispatched != 0 {
				t.Fatalf("a skipped dispatch started: %+v", result)
			}
			var skipped string
			for _, line := range strings.Split(f.logs.String(), "\n") {
				if strings.Contains(line, `"level":"INFO"`) && strings.Contains(line, `"graph_dispatch_id":`+strconv.FormatInt(dispatch.ID, 10)+`,`) && strings.Contains(line, `"session_id":`+strconv.FormatInt(session.ID, 10)+`,`) {
					skipped = line
				}
			}
			if skipped == "" {
				t.Fatalf("the %s skip of dispatch %d left no INFO line:\n%s", skip, dispatch.ID, f.logs.String())
			}
			got, err := db.LatestGraphDispatch(ctx, admitted.Instance.ID)
			linearWorkflowCheck(t, err)
			if got.ID != dispatch.ID || got.Status != "pending" {
				t.Fatalf("dispatch changed: %+v", got)
			}
		})
	}
}
