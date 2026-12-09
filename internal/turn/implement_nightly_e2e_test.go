package turn

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/bugchecks"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/store"
)

// parentSession creates the parent task's session, whose graph the
// coordinator runs on.
func parentSession(t *testing.T, db *store.DB) store.Session {
	t.Helper()
	repo, err := db.UpsertRepo(t.Context(), store.Repo{Path: t.TempDir(), Forge: store.ForgeGitHub, Owner: implementParent.Owner, Name: implementParent.Repo, RemoteURL: "git@github.com:acme/api.git", BaseBranch: "main", FeaturePrefix: "lf", WorktreeRoot: filepath.Join(t.TempDir(), "w")})
	mustProgress(t, err)
	session, err := db.GetOrCreateSession(t.Context(), repo, implementParent.Issue)
	mustProgress(t, err)
	return session
}

// seedRunner writes a JUnit report where t1 always passes and t2 fails only
// under one random-order seed, and keeps every LF_TEST_SEED it saw.
type seedRunner struct {
	mu    sync.Mutex
	bad   string
	seeds []string
}

func (r *seedRunner) run(_ context.Context, _ string, _ config.BugCheckCommand, env, _ []string) bugchecks.CommandResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	vars := map[string]string{}
	for _, pair := range env {
		k, v, _ := strings.Cut(pair, "=")
		vars[k] = v
	}
	r.seeds = append(r.seeds, vars[suiteEnvSeed])
	t2 := `<testcase classname="tests" name="t2"/>`
	failed := vars[suiteEnvSeed] == r.bad
	if failed {
		t2 = `<testcase classname="tests" name="t2"><failure message="order depends on t1"/></testcase>`
	}
	xml := `<?xml version="1.0"?><testsuites><testsuite name="all"><testcase classname="tests" name="t1"/>` + t2 + `</testsuite></testsuites>`
	if err := os.WriteFile(vars[suiteEnvJUnit], []byte(xml), 0o600); err != nil {
		return bugchecks.CommandResult{Outcome: "blocked", Reason: err.Error()}
	}
	zero, one := 0, 1
	if failed {
		return bugchecks.CommandResult{Outcome: "failed", Exit: &one, CleanupConfirmed: true, CaptureComplete: true}
	}
	return bugchecks.CommandResult{Outcome: "passed", Exit: &zero, CleanupConfirmed: true, CaptureComplete: true}
}

// TP-019: the nightly run uses three seeds; a failure that depends on one
// seed is recorded with that seed, the step fails, implement.dot routes it to
// triage and the triage hand-off carries the seed.
func TestTP019NightlyRunsThreeSeedsAndRoutesASeedFailureToTriage(t *testing.T) {
	s := newSuiteGit(t)
	s.mergeStory("story-001", "t1 passed", "t2 passed")
	runner := &seedRunner{bad: "202"}
	next := int64(200)
	s.suite.run = runner.run
	s.suite.seed = func() int64 { next++; return next }

	var out implementNightlyOutput
	outcome := s.step("nightly", s.suite.nightly, &out)
	if outcome != "failed" || out.NightlyID == 0 {
		t.Fatalf("nightly = %s %+v", outcome, out)
	}
	distinct := slices.Clone(runner.seeds)
	slices.Sort(distinct)
	distinct = slices.Compact(distinct)
	if len(distinct) != 3 || !slices.Equal(out.Seeds, []int64{201, 202, 203}) {
		t.Fatalf("the runner saw seeds %v, the run recorded %v; want 3 distinct", runner.seeds, out.Seeds)
	}
	run, err := s.db.GetImplementNightlyRun(t.Context(), out.NightlyID)
	mustProgress(t, err)
	if run.State != store.ImplementNightlyFailed || len(run.Failures) != 1 || run.Failures[0].TestID != "tests::t2" || run.Failures[0].Seed != 202 {
		t.Fatalf("the recorded nightly run = %+v", run)
	}

	// implement.dot routes the failure to triage, whose hand-off carries the seed.
	rt := &implementRuntime{opts: Options{DB: s.db}, parentRef: implementParent, generation: 1, definition: mustCaptureImplement(t)}
	session := parentSession(t, s.db)
	g := newTriageGraph(t, s.db, rt.definition.Profile, session.ID, "nightly_suite")
	if to := g.complete(g.start("nightly_suite"), outcome, out); to != "triage" {
		t.Fatalf("nightly_suite=failed routes to %s", to)
	}
	id := g.start("triage")
	note, err := rt.triageHandoff(t.Context(), s.db, g.instance, id)
	mustProgress(t, err)
	for _, want := range []string{`"source":"nightly"`, fmt.Sprintf(`"nightly_id":%d`, out.NightlyID), `"seeds":[201,202,203]`, `"id":"tests::t2"`, `"seed":202`} {
		if !strings.Contains(note, want) {
			t.Errorf("the triage hand-off misses %s:\n%s", want, note)
		}
	}
	// A verdict tied to the seed is accepted for the nightly failure.
	v := agentresult.ImplementTriage{Verdict: agentresult.TriageTestWrong, Tests: []string{"tests::t2"}, Reasoning: "t2 depends on t1 running first.", Seed: 202}
	g.complete(id, "success", answer(&v))
	res, err := rt.triageRoute(t.Context(), rt.opts, g.request("triage_route"))
	mustProgress(t, err)
	if res.Outcome != "test_wrong" {
		t.Fatalf("triage_route on the nightly failure = %s %s", res.Outcome, res.Output)
	}
}
