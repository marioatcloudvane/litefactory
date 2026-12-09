package turn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
)

// triageGraph is a coordinator graph instance of the parent session whose
// attempts the test records in the order the captured implement.dot routes
// them. Agent nodes are played by the test ("triage-scripts"); factory steps
// run their real handlers and their outputs are recorded as the graph would.
type triageGraph struct {
	t        *testing.T
	db       *store.DB
	profile  *graphexec.Profile
	instance int64
	current  string
	at       time.Time
	trail    []string
}

func newTriageGraph(t *testing.T, db *store.DB, profile *graphexec.Profile, sessionID int64, start string) *triageGraph {
	t.Helper()
	ctx, at := t.Context(), time.Now().UTC()
	def, err := db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "builtin", Mode: "implement", ProfileVersion: 1, Path: "implement.dot", Digest: strings.Repeat("6", 64), CreatedAt: at})
	mustProgress(t, err)
	instance, err := db.CreateGraphInstance(ctx, store.GraphInstance{SessionID: sessionID, DefinitionID: def.ID, Status: store.GraphRunning, CurrentNode: start, StartedAt: at, NextDueAt: at})
	mustProgress(t, err)
	return &triageGraph{t: t, db: db, profile: profile, instance: instance.ID, current: start, at: at}
}

// start opens an attempt of the current node, which must be node.
func (g *triageGraph) start(node string) int64 {
	g.t.Helper()
	if node != g.current {
		g.t.Fatalf("the graph is at %q, not %q (trail %v)", g.current, node, g.trail)
	}
	n, _ := g.profile.Node(node)
	g.at = g.at.Add(time.Second)
	attempt, err := g.db.StartGraphNodeAttempt(g.t.Context(), store.GraphAttemptStart{InstanceID: g.instance, Node: node, FactoryStep: n.Action != ResearchAgentAction, StartedAt: g.at})
	mustProgress(g.t, err)
	return attempt.ID
}

// complete finishes an attempt with outcome and output and moves the graph
// to the node implement.dot routes the outcome to, which it returns.
func (g *triageGraph) complete(id int64, outcome string, output any) string {
	g.t.Helper()
	next, ok := graphexec.Decide(g.profile, g.current, outcome)
	if !ok {
		g.t.Fatalf("implement.dot has no edge %s=%s (trail %v)", g.current, outcome, g.trail)
	}
	g.at = g.at.Add(time.Second)
	c := store.GraphCompletion{Status: store.GraphSucceeded, Outcome: outcome, FinishedAt: g.at, InstanceStatus: store.GraphRunning,
		Transition: &store.GraphTransition{InstanceID: g.instance, FromNode: g.current, ToNode: next, OnOutcome: outcome, At: g.at}}
	if output != nil {
		raw, ok := output.(json.RawMessage)
		if !ok {
			var err error
			raw, err = json.Marshal(output)
			mustProgress(g.t, err)
		}
		c.Outputs = []store.GraphOutput{{Kind: store.GraphOutputJSON, Payload: raw}}
	}
	mustProgress(g.t, g.db.CompleteGraphNodeAttempt(g.t.Context(), id, c))
	g.trail = append(g.trail, g.current+":"+outcome)
	g.current = next
	return next
}

// record runs start and complete in one.
func (g *triageGraph) record(node, outcome string, output any) (int64, string) {
	g.t.Helper()
	id := g.start(node)
	return id, g.complete(id, outcome, output)
}

// request is the activity request of a factory step at node.
func (g *triageGraph) request(node string) ActivityRequest {
	n, _ := g.profile.Node(node)
	return ActivityRequest{Mode: agent.ModeImplement, InstanceID: g.instance, Node: node, Attrs: n.Attrs}
}

// answer is a scripted completed agent answer, optionally with a verdict.
func answer(verdict *agentresult.ImplementTriage) agentresult.ResearchNode {
	return agentresult.ResearchNode{Version: 1, Response: agentresult.ImplementResponseCompleted, Result: agentresult.Result{
		Outcome: agentresult.ImplementResponseCompleted, Comment: "done", Payload: agentresult.Payload{Implement: &agentresult.Implement{Triage: verdict}},
	}}
}

// triageScripts are the test manager's scripted verdicts on failing tests.
func triageScripts(tests []string) map[string]agentresult.ImplementTriage {
	return map[string]agentresult.ImplementTriage{
		agentresult.TriageTestWrong: {Verdict: agentresult.TriageTestWrong, Tests: tests, Reasoning: "The test asserts the old health route name, which the plan renamed."},
		agentresult.TriageProductWrong: {Verdict: agentresult.TriageProductWrong, Tests: tests, Reasoning: "story-002 removed the health route story-001 relies on.",
			Behaviour: "GET /health must still answer ok", Criterion: "story-001 AC-001", Location: "app/main.py: health", Story: "story-002"},
		agentresult.TriageSpansStories: {Verdict: agentresult.TriageSpansStories, Tests: tests, Reasoning: "story-001 and story-002 disagree about the route.", Story: "story-001, story-002"},
		agentresult.TriageFlaky:        {Verdict: agentresult.TriageFlaky, Tests: tests, Reasoning: "Fails on a timing race only.", Issue: "#77"},
	}
}

// triageFlow is the cross-story fixture on real git: story-001 adds
// create_order and its planned test, which also needs the health route of
// main; story-002 rewrites app/main.py without it, so story-001's test turns
// red only after story-002 merges.
type triageFlow struct {
	*testFirstFlow
	graph *triageGraph
	test  string
}

const triageTestFile = "tests/test_tp_010_orders.py"

const triageTestBody = "# requires: app/orders.py: def create_order\n# requires: app/main.py: def health\n\n\ndef test_tp_010_posting_a_valid_order_stores_it(client):\n    assert client.post(\"/orders\", json={\"sku\": \"a\"}).status_code == 201\n"

const triageMainWithoutHealth = "from fastapi import FastAPI\n\napp = FastAPI()\n\n\n@app.get(\"/status\")\ndef status():\n    return {\"status\": \"ok\"}\n"

func newTriageFlow(t *testing.T) *triageFlow {
	t.Helper()
	fl := newTestFirstFlow(t, true)
	fl.ready()
	// The test engineer's planned test for story-001 lands on the feature branch.
	writeTestFirstFiles(t, fl.checkout(), map[string]string{triageTestFile: triageTestBody})
	if got, out := fl.saved("test_engineer_saved", "test_engineer"); got != "saved" {
		t.Fatalf("test_engineer_saved = %s %+v", got, out)
	}
	return &triageFlow{testFirstFlow: fl}
}

// syncCheckout brings the coordinator checkout to the feature head, as the
// coordinator's checkout is before an agent runs on it.
func (tf *triageFlow) syncCheckout() {
	tf.t.Helper()
	dir := tf.checkout()
	tf.repo.GitIn(dir, "fetch", "--quiet", "origin")
	tf.repo.GitIn(dir, "reset", "--quiet", "--hard", "origin/"+implementFeature)
}

// regress merges story-001 (clean suite) and then story-002, whose
// after-merge suite turns story-001's test red, and records the regression
// suite in the graph. It returns the regression output.
func (tf *triageFlow) regress() implementSuiteOutput {
	tf.t.Helper()
	tf.pushStory("story-001", "app/orders.py", "def create_order(sku):\n    return {\"sku\": sku}\n")
	if first := tf.mergeStory("story-001"); first.State != "clean" {
		tf.t.Fatalf("story-001's test passes alone: %+v", first)
	}
	tf.pushStory("story-002", "app/main.py", triageMainWithoutHealth)
	out := tf.mergeStory("story-002")
	if out.State != "regression" || len(out.Regressions) != 1 || !strings.Contains(out.Regressions[0], "tp_010") || out.Story != "story-002" {
		tf.t.Fatalf("after story-002's merge story-001's test is a regression: %+v", out)
	}
	tf.test = out.Regressions[0]
	if gate := tf.gate(); gate != "stopped" {
		tf.t.Fatalf("the merge gate stops on the regression: %s", gate)
	}
	tf.graph = newTriageGraph(tf.t, tf.db, tf.coord.definition.Profile, tf.coord.req.SessionID, "suite_after_merge")
	if next := tf.graph.complete(tf.graph.start("suite_after_merge"), "regression", out); next != "triage" {
		tf.t.Fatalf("suite_after_merge=regression routes to %s", next)
	}
	tf.syncCheckout()
	return out
}

func (tf *triageFlow) gate() string {
	tf.t.Helper()
	res, err := tf.suite.mergeGate(tf.t.Context(), Options{}, tf.req())
	mustProgress(tf.t, err)
	return res.Outcome
}

// triage plays the test manager with a scripted verdict, checking its hand-off
// carries the failure's facts, and runs the real triage route. work runs while
// the agent "works" in the checkout.
func (tf *triageFlow) triage(verdict agentresult.ImplementTriage, work func()) (string, triageOutput, string) {
	tf.t.Helper()
	ctx := tf.t.Context()
	id := tf.graph.start("triage")
	note, err := tf.coord.triageHandoff(ctx, tf.db, tf.graph.instance, id)
	mustProgress(tf.t, err)
	if work != nil {
		work()
	}
	tf.graph.complete(id, "success", answer(&verdict))
	res, err := tf.coord.triageRoute(ctx, tf.opts, tf.graph.request("triage_route"))
	mustProgress(tf.t, err)
	var out triageOutput
	mustProgress(tf.t, json.Unmarshal(res.Output, &out))
	tf.graph.complete(tf.graph.start("triage_route"), res.Outcome, json.RawMessage(res.Output))
	return res.Outcome, out, note
}

// fixHandoff opens the fix agent's attempt and returns its hand-off note.
func (tf *triageFlow) fixHandoff(node string) (int64, string) {
	tf.t.Helper()
	id := tf.graph.start(node)
	note, err := tf.coord.triageHandoff(tf.t.Context(), tf.db, tf.graph.instance, id)
	mustProgress(tf.t, err)
	return id, note
}

func (tf *triageFlow) readTest() []byte {
	tf.t.Helper()
	raw, err := os.ReadFile(filepath.Join(tf.checkout(), filepath.FromSlash(triageTestFile)))
	mustProgress(tf.t, err)
	return raw
}

// TP-016: each verdict reaches its place. test_wrong goes to the test
// engineer with the reasoning, product_wrong to the story worker with
// behaviour, criterion and likely location, spans_stories to the owner
// report. The failing test is byte-identical after triage, and a triage
// that edits a file is refused as retry.
func TestTP016TriageVerdictsReachTheirPlace(t *testing.T) {
	cases := []struct {
		verdict, outcome, next, fixNode string
		want                            []string
	}{
		{agentresult.TriageTestWrong, "test_wrong", "test_fix", "test_fix", []string{"old health route name"}},
		{agentresult.TriageProductWrong, "product_wrong", "product_fix", "product_fix", []string{"GET /health must still answer ok", "AC-001", "app/main.py: health"}},
		{agentresult.TriageSpansStories, "spans_stories", "regression_report", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.verdict, func(t *testing.T) {
			tf := newTriageFlow(t)
			suite := tf.regress()
			before := tf.readTest()
			outcome, out, note := tf.triage(triageScripts([]string{tf.test})[tc.verdict], nil)
			for _, want := range []string{`"triage"`, tf.test, suite.Commit, suite.LastGreen, "story-002"} {
				if !strings.Contains(note, want) {
					t.Errorf("the triage hand-off does not carry %q:\n%s", want, note)
				}
			}
			if outcome != tc.outcome || out.Verdict == nil || out.Origin == nil || out.Origin.RunID != suite.RunID {
				t.Fatalf("triage_route = %s %+v (unusable %q)", outcome, out, out.Unusable)
			}
			if tf.graph.current != tc.next {
				t.Fatalf("triage_route=%s routes to %s, want %s", outcome, tf.graph.current, tc.next)
			}
			if after := tf.readTest(); string(after) != string(before) {
				t.Fatalf("the failing test changed during triage")
			}
			if tc.fixNode == "" {
				return
			}
			_, handoff := tf.fixHandoff(tc.fixNode)
			if !strings.Contains(handoff, `"triage_verdict"`) || !strings.Contains(handoff, tf.test) {
				t.Fatalf("%s hand-off carries no verdict:\n%s", tc.fixNode, handoff)
			}
			for _, want := range tc.want {
				if !strings.Contains(handoff, want) {
					t.Errorf("%s hand-off misses %q:\n%s", tc.fixNode, want, handoff)
				}
			}
		})
	}
	t.Run("a triage that edits files is refused", func(t *testing.T) {
		tf := newTriageFlow(t)
		tf.regress()
		before := tf.readTest()
		outcome, out, _ := tf.triage(triageScripts([]string{tf.test})[agentresult.TriageTestWrong], func() {
			writeTestFirstFiles(t, tf.checkout(), map[string]string{triageTestFile: "def test_tp_010_posting_a_valid_order_stores_it(client):\n    pass\n"})
		})
		if outcome != "retry" || !strings.Contains(out.Unusable, "changed files") || len(out.Files) != 1 || out.Files[0] != triageTestFile {
			t.Fatalf("an editing triage = %s %+v", outcome, out)
		}
		if tf.graph.current != "regression_report" {
			t.Fatalf("triage_route=retry routes to %s", tf.graph.current)
		}
		_ = before
	})
	t.Run("an unknown or invalid verdict is retry", func(t *testing.T) {
		tf := newTriageFlow(t)
		tf.regress()
		bad := triageScripts([]string{"tests.test_other::nope"})[agentresult.TriageTestWrong]
		if outcome, out, _ := tf.triage(bad, nil); outcome != "retry" || !strings.Contains(out.Unusable, "did not list") {
			t.Fatalf("a verdict on a test the failure did not list = %s %+v", outcome, out)
		}
	})
}

// productFix plays the story worker on the coordinator checkout, then runs
// the real product_fix_saved step.
func (tf *triageFlow) productFix(files map[string]string) (string, testPrepOutput) {
	tf.t.Helper()
	id, _ := tf.fixHandoff("product_fix")
	writeTestFirstFiles(tf.t, tf.checkout(), files)
	tf.graph.complete(id, "success", answer(nil))
	res, err := tf.coord.fixSaved(tf.t.Context(), tf.opts, tf.graph.request("product_fix_saved"))
	mustProgress(tf.t, err)
	var out testPrepOutput
	mustProgress(tf.t, json.Unmarshal(res.Output, &out))
	tf.graph.complete(tf.graph.start("product_fix_saved"), res.Outcome, json.RawMessage(res.Output))
	return res.Outcome, out
}

// rerunSuite runs suite_after_merge on the current feature head and records it.
func (tf *triageFlow) rerunSuite() implementSuiteOutput {
	tf.t.Helper()
	res, err := tf.suite.suite(tf.t.Context(), Options{}, tf.req())
	mustProgress(tf.t, err)
	var out implementSuiteOutput
	mustProgress(tf.t, json.Unmarshal(res.Output, &out))
	out.State = res.Outcome
	tf.graph.complete(tf.graph.start("suite_after_merge"), res.Outcome, json.RawMessage(res.Output))
	return out
}

const triageMainFixed = "from fastapi import FastAPI\n\napp = FastAPI()\n\n\n@app.get(\"/health\")\ndef health():\n    return {\"status\": \"ok\"}\n\n\n@app.get(\"/status\")\ndef status():\n    return {\"status\": \"ok\"}\n"

// TP-017: after a product-wrong fix is saved the feature head moves, the
// suite reruns, the regression clears and the merge gate opens again.
func TestTP017ProductFixClearsTheRegressionAndReopensTheGate(t *testing.T) {
	tf := newTriageFlow(t)
	suite := tf.regress()
	if outcome, out, _ := tf.triage(triageScripts([]string{tf.test})[agentresult.TriageProductWrong], nil); outcome != "product_wrong" {
		t.Fatalf("triage = %s %+v", outcome, out)
	}
	head := tf.remoteFeature()
	if head != suite.Commit {
		t.Fatalf("the feature head is the regressed commit before the fix: %s vs %s", head, suite.Commit)
	}
	outcome, out := tf.productFix(map[string]string{"app/main.py": triageMainFixed})
	if outcome != "saved" || len(out.Files) != 1 || out.Files[0] != "app/main.py" {
		t.Fatalf("product_fix_saved = %s %+v", outcome, out)
	}
	if tf.graph.current != "suite_after_merge" {
		t.Fatalf("product_fix_saved=saved routes to %s", tf.graph.current)
	}
	if moved := tf.remoteFeature(); moved == head {
		t.Fatal("the saved fix did not move the feature head")
	}
	rerun := tf.rerunSuite()
	if rerun.State != "clean" || len(rerun.Regressions) != 0 || rerun.Commit == suite.Commit {
		t.Fatalf("the suite after the fix = %+v", rerun)
	}
	if tf.graph.current != "merge_gate" {
		t.Fatalf("suite_after_merge=clean routes to %s", tf.graph.current)
	}
	if got := tf.gate(); got != "open" {
		t.Fatalf("the merge gate after the fix = %s, want open", got)
	}
	for _, tc := range tf.suiteTests(rerun.RunID) {
		if tc.TestID == tf.test && !tc.Green() {
			t.Fatalf("story-001's test is green again: %+v", tc)
		}
	}
}

// TP-018 (turn half): only the triage route quarantines, from a flaky
// verdict with an issue; the quarantined failure no longer stops merges.
func TestTP018FlakyVerdictQuarantinesAndOpensTheGate(t *testing.T) {
	tf := newTriageFlow(t)
	tf.regress()
	if qs, err := tf.db.ListImplementQuarantines(t.Context(), implementParent.String()); err != nil || len(qs) != 0 {
		t.Fatalf("nothing is quarantined before triage: %+v %v", qs, err)
	}
	noIssue := triageScripts([]string{tf.test})[agentresult.TriageFlaky]
	noIssue.Issue = ""
	if outcome, out, _ := tf.triage(noIssue, nil); outcome != "retry" || !strings.Contains(out.Unusable, "issue") {
		t.Fatalf("a flaky verdict without an issue = %s %+v", outcome, out)
	}
	if qs, _ := tf.db.ListImplementQuarantines(t.Context(), implementParent.String()); len(qs) != 0 {
		t.Fatalf("a refused verdict quarantined: %+v", qs)
	}

	tf2 := newTriageFlow(t)
	tf2.regress()
	outcome, out, _ := tf2.triage(triageScripts([]string{tf2.test})[agentresult.TriageFlaky], nil)
	if outcome != "quarantined" || len(out.Quarantines) != 1 {
		t.Fatalf("a flaky verdict with an issue = %s %+v (unusable %q)", outcome, out, out.Unusable)
	}
	if tf2.graph.current != "merge_gate" {
		t.Fatalf("triage_route=quarantined routes to %s", tf2.graph.current)
	}
	qs, err := tf2.db.ListImplementQuarantines(t.Context(), implementParent.String())
	if err != nil || len(qs) != 1 || qs[0].TestID != tf2.test || qs[0].Issue != "#77" || qs[0].Author != triageAuthor || qs[0].TriageAttemptID != out.TriageAttempt {
		t.Fatalf("the quarantine names the test, issue, author and triage answer: %+v %v", qs, err)
	}
	if got := tf2.gate(); got != "open" {
		t.Fatalf("the merge gate with the regression quarantined = %s, want open", got)
	}
}

// TP-018 (suite half, "quarantine-clock"): a quarantined failure is no
// regression while the quarantine holds; on day 8 the test counts again.
func TestTP018QuarantineHoldsSevenDaysThenTheTestCountsAgain(t *testing.T) {
	s := newSuiteGit(t)
	now := implementClock
	s.suite.bindings.Now = func() time.Time { return now }
	s.mergeStory("story-001", "t1 passed", "t2 passed")
	if outcome, _ := s.runSuite(); outcome != "clean" {
		t.Fatalf("baseline = %s", outcome)
	}
	if _, err := s.db.QuarantineImplementTest(t.Context(), store.ImplementQuarantine{Parent: implementParent.String(), Generation: 1, TestID: "tests::t2", Issue: "#77", Author: triageAuthor, CreatedAt: now}); err == nil {
		t.Fatal("a quarantine without a triage answer is refused")
	}
	if _, err := s.db.QuarantineImplementTest(t.Context(), store.ImplementQuarantine{Parent: implementParent.String(), Generation: 1, TestID: "tests::t2", Author: triageAuthor, TriageAttemptID: 9, CreatedAt: now}); err == nil {
		t.Fatal("a quarantine without an issue is refused")
	}
	if _, err := s.db.QuarantineImplementTest(t.Context(), store.ImplementQuarantine{Parent: implementParent.String(), Generation: 1, TestID: "tests::t2", Issue: "#77", Author: triageAuthor, TriageAttemptID: 9, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	s.mergeStory("story-002", "t2 failed")
	outcome, out := s.runSuite()
	if outcome != "clean" {
		t.Fatalf("a quarantined failure does not stop merges: %s %+v", outcome, out)
	}
	if got := s.gate(); got != "open" {
		t.Fatalf("gate = %s", got)
	}
	now = now.Add(7*24*time.Hour - time.Minute)
	s.pushFeature("results/day7.txt", "t2 failed")
	if outcome, _ := s.runSuite(); outcome != "clean" {
		t.Fatalf("on day 7 the quarantine still holds: %s", outcome)
	}
	now = implementClock.Add(8 * 24 * time.Hour)
	s.pushFeature("results/day8.txt", "t2 failed")
	if outcome, out := s.runSuite(); outcome != "regression" || len(out.Regressions) != 1 || out.Regressions[0] != "tests::t2" {
		t.Fatalf("on day 8 the test counts again: %s %+v", outcome, out)
	}
	if got := s.gate(); got != "stopped" {
		t.Fatalf("gate on day 8 = %s, want stopped", got)
	}
}
