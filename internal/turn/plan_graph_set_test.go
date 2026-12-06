package turn

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	ar "github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// setAnswer is what a fake set-stage agent submits: a proposed set, an ask, or a
// process that ends without a result.
type setAnswer struct {
	Entries []ar.PlanStorySetEntry
	Ask     bool
	Stop    agent.Outcome
	// Before runs inside the agent's call, to change saved state while it works.
	Before func()
}

func setEntry(id, name string, deps ...string) ar.PlanStorySetEntry {
	return ar.PlanStorySetEntry{ID: id, Name: name, Intent: "Deliver " + name, DependsOn: deps}
}

// graphSetFixture is a graph Plan session with an empty scope, so it starts at
// the set stage. script chooses the answer for the n-th agent call, counted from 1.
func graphSetFixture(t *testing.T, script func(call int) setAnswer) (*fixture, Request, *int, *fakeForge) {
	t.Helper()
	calls := 0
	runner := lifecycleMCPHost(func(_ context.Context, req agent.Request) (*agent.RunResult, error) {
		calls++
		if req.Graph == nil || req.Mode != "plan" || !strings.Contains(req.Prompt, "Factory-selected stage: set;") {
			t.Fatal("the set stage prompt carries no set binding")
		}
		answer := script(calls)
		if answer.Before != nil {
			answer.Before()
		}
		if answer.Stop != 0 {
			return &agent.RunResult{Outcome: answer.Stop, Reason: "scripted stop", FinishedAt: time.Now()}, nil
		}
		result, response := ar.Result{Outcome: "completed", Comment: "Here is the proposed split.", Payload: ar.Payload{Plan: &ar.Plan{StorySet: &ar.PlanStorySet{Entries: answer.Entries}}}}, "done"
		if answer.Ask {
			result, response = ar.Result{Outcome: "incomplete", Reason: "The scope is unclear.", Comment: "Please clarify.", Questions: []ar.Question{{ID: "q-1", Audience: "business", Text: "Which parts are in scope?"}}, Payload: ar.Payload{Plan: &ar.Plan{}}}, "ask"
		}
		envelope, err := json.Marshal(ar.ResearchNode{Version: 1, Response: response, Result: result})
		if err != nil {
			t.Fatal(err)
		}
		submitLiveResult(t, req, string(envelope))
		return &agent.RunResult{Outcome: agent.OutcomeSucceeded, ResultText: string(envelope), FinishedAt: time.Now()}, nil
	})
	f, _, base, forge := setupGraphPlanFixture(t, runner, false)
	return f, base, &calls, forge
}

func nextTrigger(base Request, id int64, body string) Request {
	base.Trigger = Trigger{CommentID: id, Body: body, Author: "owner", AuthorID: 7}
	base.Command = Command{Kind: KindFreeText, Text: body}
	return base
}

var threeStories = []ar.PlanStorySetEntry{setEntry("s1", "Storage", "s2"), setEntry("s2", "Schema"), setEntry("s3", "Screens", "s1", "s2")}

func setRuntime(f *fixture, base Request, stage string) *planGraphRuntime {
	return &planGraphRuntime{opts: f.opts, req: base, result: Result{Ref: f.ref()}, parentRef: f.ref(), parentNumber: f.ref().Issue, stage: stage}
}

func setRetained(entries ...ar.PlanStorySetEntry) planRetained {
	return planRetained{Response: "done", Set: &ar.PlanStorySet{Entries: entries}}
}

func setReceiptOf(t *testing.T, got ActivityResult) PlanStoryReceipt {
	t.Helper()
	var receipt PlanStoryReceipt
	mustProgress(t, json.Unmarshal(got.Output, &receipt))
	return receipt
}

// A set cannot replace a promoted one, cannot be proposed for a scope with stories
// and cannot be proposed outside the set stage. Each is a failing outcome with the
// reason, which the graph routes to the failure comment. The promoted set itself
// is untouched, and applying the promoted set's own content again changes nothing.
func TestPlanSet_PromotedSetStoriesAndWrongStageAreRefused(t *testing.T) {
	promoted := planbrief.PlanState{SharedRevision: "initial", StorySet: &planbrief.PlanStorySetState{Revision: planbrief.PlanStorySetRevision([]planbrief.PlanStorySetEntry{{ID: "s1", Name: "Storage", Intent: "Deliver Storage"}}), Entries: []planbrief.PlanStorySetEntry{{ID: "s1", Name: "Storage", Intent: "Deliver Storage"}}, Promoted: true, Keys: map[string]string{"s1": "story-001"}}}
	promoted.StorySet.PromotedRevision = promoted.StorySet.Revision
	withStories := planbrief.PlanState{SharedRevision: "initial", Stories: []planbrief.PlanStoryState{{Key: "story-001", Stage: "story", Approvals: map[string]string{}}}}
	f, base, _, _ := graphSetFixture(t, func(int) setAnswer { return setAnswer{} })
	for _, tt := range []struct {
		name    string
		state   planbrief.PlanState
		stage   string
		entries []ar.PlanStorySetEntry
		outcome string
		detail  string
	}{
		{"a different set after promotion", promoted, "set", []ar.PlanStorySetEntry{setEntry("s1", "Other")}, "conflict", "already promoted"},
		{"the promoted set again", promoted, "set", []ar.PlanStorySetEntry{{ID: "s1", Name: "Storage", Intent: "Deliver Storage"}}, "applied", "nothing changed"},
		{"a scope with stories", withStories, "set", []ar.PlanStorySetEntry{setEntry("s1", "Storage")}, "conflict", "already has stories"},
		{"a story stage", planbrief.PlanState{SharedRevision: "initial"}, "story", []ar.PlanStorySetEntry{setEntry("s1", "Storage")}, "failed", "only at the set stage"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, rev, err := f.db.GetPlanWorkflowState(t.Context(), f.ref().String())
			mustProgress(t, err)
			_, err = f.db.SavePlanWorkflowState(t.Context(), f.ref().String(), rev, tt.state)
			mustProgress(t, err)
			before := graphPlanState(t, f)
			got, err := setRuntime(f, base, tt.stage).setEffect(t.Context(), ActivityRequest{InstanceID: 1, NodeAttemptID: 2}, setRetained(tt.entries...))
			if err != nil || got.Outcome != tt.outcome {
				t.Fatalf("outcome %q err=%v, want %q", got.Outcome, err, tt.outcome)
			}
			if receipt := setReceiptOf(t, got); receipt.Outcome != tt.outcome || !strings.Contains(receipt.Detail, tt.detail) {
				t.Fatalf("receipt %+v lacks %q", receipt, tt.detail)
			}
			after := graphPlanState(t, f)
			b, _ := json.Marshal(before)
			a, _ := json.Marshal(after)
			if string(a) != string(b) {
				t.Fatalf("a refused or repeated set changed saved state:\n%s\n%s", b, a)
			}
		})
	}
}

// The set effect is idempotent over saved state: applying the same retained set
// twice, as a replay or recovery would, records one revision and one state write.
func TestPlanSet_EffectIsIdempotentOverSavedState(t *testing.T) {
	f, base, _, _ := graphSetFixture(t, func(int) setAnswer { return setAnswer{} })
	_, err := f.db.SavePlanWorkflowState(t.Context(), f.ref().String(), 0, planbrief.PlanState{SharedRevision: "initial"})
	mustProgress(t, err)
	r := setRuntime(f, base, "set")
	first, err := r.setEffect(t.Context(), ActivityRequest{InstanceID: 1, NodeAttemptID: 2}, setRetained(threeStories...))
	mustProgress(t, err)
	_, rev1, err := f.db.GetPlanWorkflowState(t.Context(), f.ref().String())
	mustProgress(t, err)
	second, err := r.setEffect(t.Context(), ActivityRequest{InstanceID: 1, NodeAttemptID: 2}, setRetained(threeStories...))
	mustProgress(t, err)
	_, rev2, err := f.db.GetPlanWorkflowState(t.Context(), f.ref().String())
	mustProgress(t, err)
	if first.Outcome != "applied" || second.Outcome != "applied" || setReceiptOf(t, first).Revision != setReceiptOf(t, second).Revision || rev1 != rev2 {
		t.Fatalf("repeat changed state: %q %q revisions %d %d", first.Outcome, second.Outcome, rev1, rev2)
	}
}
