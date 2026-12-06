package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/teamsource"
	"github.com/cloudvane/litefactory/internal/teamsource/teamsourcetest"
)

// repinFixture admits a Research instance on an old graph that the current
// factory no longer accepts, as a deploy that changed the graph leaves it,
// with the instance at node and its next graph dispatch parked there.
func repinFixture(t *testing.T, node string) (*fixture, *teamsource.WorkflowDefinition, graphexec.Registry, store.WorkflowAdmission, store.GraphDispatch) {
	t.Helper()
	ctx := t.Context()
	f := newFixture(t, nil)
	specs, err := ResearchSpecs()
	if err != nil {
		t.Fatal(err)
	}
	current, err := fixtureInstalled(teamsourcetest.CaptureResearch(ctx, specs))
	if err != nil {
		t.Fatal(err)
	}
	oldFiles := map[string][]byte{}
	for name, raw := range current.Files {
		oldFiles[name] = raw
	}
	dot := current.Origin.GraphFile
	oldDot := bytes.Replace(oldFiles[dot], []byte(`report   [lf_action="lf_comment"`), []byte(`report   [lf_action="lf_research_brief"`), 1)
	if bytes.Equal(oldDot, oldFiles[dot]) {
		t.Fatal("fixture graph did not change")
	}
	oldFiles[dot] = oldDot
	oldProfile, err := graphexec.ParseProfile(oldDot)
	if err != nil {
		t.Fatal(err)
	}
	oldTopology, err := graphexec.SemanticDigest(oldProfile)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := f.db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: current.Profile.Team, Mode: "research", ProfileVersion: current.Profile.ProfileVersion, Path: "research/research.dot", Digest: oldProfile.Digest, TeamSnapshotDigest: current.Digest, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(oldFiles)
	if err != nil {
		t.Fatal(err)
	}
	old, err := f.db.AdmitResearchLaunch(ctx, store.ResearchLaunch{SessionID: f.session.ID, TriggerID: testComment - 1, DefinitionID: pin.ID, Mode: "research", Start: node, ContentDigest: current.Digest, TopologyDigest: oldTopology, Files: raw, Provenance: store.WorkflowProvenance(current.Origin)})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	dispatch, err := f.db.ParkGraphInstance(ctx, old.Instance.ID, node, now, now)
	if err != nil {
		t.Fatal(err)
	}
	f.opts.WorkflowSource = func(context.Context, store.Repo, agent.Workflow, graphexec.Registry) (*teamsource.WorkflowDefinition, error) {
		return current, nil
	}
	return f, current, specs, old, dispatch
}

func dispatchRequest(f *fixture, d store.GraphDispatch) Request {
	req := f.request()
	req.Mode = agent.ModeResearch
	req.Trigger.CommentID = d.TriggerID()
	return req
}

// A task pinned to an old graph continues on the installed graph at its next
// node instead of being refused after a deploy.
func TestGraphDispatchMovesToInstalledGraphAtNextNode(t *testing.T) {
	ctx := t.Context()
	f, current, specs, old, dispatch := repinFixture(t, "report")
	req := dispatchRequest(f, dispatch)
	definition, err := capturedWorkflow(ctx, f.opts, req, agent.WorkflowResearch, specs)
	if err != nil {
		t.Fatalf("dispatch on the old pinned graph was refused: %v", err)
	}
	if definition.Digest != current.Digest {
		t.Fatal("dispatch did not continue on the installed graph")
	}
	instance, err := f.db.GetGraphInstance(ctx, old.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := f.db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		t.Fatal(err)
	}
	if instance.Status != store.GraphRunning || instance.CurrentNode != "report" || pin.Digest != current.Profile.Digest || pin.Mode != "research" {
		t.Fatalf("instance not re-pinned at its node: %+v %+v", instance, pin)
	}
	saved, err := f.db.WorkflowCaptureForAdmission(ctx, f.session.ID, req.Trigger.CommentID, "research")
	if err != nil || saved.ContentDigest != current.Digest {
		t.Fatalf("dispatch does not use the new capture: %+v %v", saved, err)
	}
	// The same dispatch again restores the new pin without another move.
	again, err := capturedWorkflow(ctx, f.opts, req, agent.WorkflowResearch, specs)
	if err != nil || again.Profile.Digest != pin.Digest {
		t.Fatalf("replayed dispatch: %v", err)
	}
	if transitions, err := f.db.ListGraphTransitions(ctx, instance.ID); err != nil || len(transitions) != 0 {
		t.Fatalf("an unchanged node needs no owner note: %+v %v", transitions, err)
	}
}

// A node the new graph no longer has continues at the new graph's start, with
// a transition the owner sees as a notice.
func TestGraphDispatchOnRemovedNodeRestartsAtStart(t *testing.T) {
	ctx := t.Context()
	f, current, specs, old, dispatch := repinFixture(t, "retired_step")
	if _, err := capturedWorkflow(ctx, f.opts, dispatchRequest(f, dispatch), agent.WorkflowResearch, specs); err != nil {
		t.Fatalf("dispatch on a removed node was refused: %v", err)
	}
	instance, err := f.db.GetGraphInstance(ctx, old.Instance.ID)
	if err != nil || instance.CurrentNode != current.Profile.Start {
		t.Fatalf("instance did not restart at the new start: %+v %v", instance, err)
	}
	transitions, err := f.db.ListGraphTransitions(ctx, instance.ID)
	if err != nil || len(transitions) != 1 || transitions[0].FromNode != "retired_step" || transitions[0].ToNode != current.Profile.Start || transitions[0].OnOutcome != "graph_updated" {
		t.Fatalf("no owner-visible move: %+v %v", transitions, err)
	}
}

// A node that is executing keeps the definition it started on.
func TestGraphRepinNeverMovesAnExecutingNode(t *testing.T) {
	ctx := t.Context()
	f, _, specs, old, dispatch := repinFixture(t, "report")
	if _, err := f.db.StartGraphNodeAttempt(ctx, store.GraphAttemptStart{InstanceID: old.Instance.ID, Node: "report", FactoryStep: true, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := capturedWorkflow(ctx, f.opts, dispatchRequest(f, dispatch), agent.WorkflowResearch, specs); err == nil {
		t.Fatal("an executing node on an obsolete graph was moved")
	}
	instance, err := f.db.GetGraphInstance(ctx, old.Instance.ID)
	if err != nil || instance.DefinitionID != old.Instance.DefinitionID {
		t.Fatalf("executing instance was re-pinned: %+v %v", instance, err)
	}
	if _, err := f.db.RepinGraphDispatch(ctx, store.GraphRepin{SessionID: f.session.ID, TriggerID: dispatch.TriggerID(), Team: "t", Path: "research/research.dot", Digest: "0000000000000000000000000000000000000000000000000000000000000000", ProfileVersion: 1, Node: "report", Files: []byte("{}")}); !errors.Is(err, store.ErrGraphNodeActive) {
		t.Fatalf("store moved an executing node: %v", err)
	}
}

// An owner comment between nodes of a re-pinned instance, with no open wait
// and no executing node, resolves to the newest capture instead of refusing.
func TestOwnerCommentAfterRepinUsesNewestCapture(t *testing.T) {
	ctx := t.Context()
	f, current, specs, old, dispatch := repinFixture(t, "report")
	if _, err := capturedWorkflow(ctx, f.opts, dispatchRequest(f, dispatch), agent.WorkflowResearch, specs); err != nil {
		t.Fatal(err)
	}
	newest, err := f.db.WorkflowCaptureForAdmission(ctx, f.session.ID, dispatch.TriggerID(), "research")
	if err != nil || newest.InstanceID != old.Instance.ID || newest.ID == old.LaunchID {
		t.Fatalf("no second capture after the repin: %+v %v", newest, err)
	}
	req := f.request()
	req.Mode = agent.ModeResearch
	saved, err := f.db.WorkflowCaptureForAdmission(ctx, f.session.ID, req.Trigger.CommentID, "research")
	if err != nil || saved.ID != newest.ID {
		t.Fatalf("owner comment did not resolve to the newest capture: %+v %v", saved, err)
	}
	definition, err := capturedWorkflow(ctx, f.opts, req, agent.WorkflowResearch, specs)
	if err != nil || definition.Digest != current.Digest {
		t.Fatalf("owner comment between nodes was refused: %v", err)
	}
}
