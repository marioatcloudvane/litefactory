package turn

import (
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/store"
)

// autoStoryBody is an approved story body whose (Auto) criterion AC-001 is
// covered by the given test-plan entry.
func autoStoryBody(tp string) string {
	return "## Acceptance Criteria\n\n- [ ] AC-001: the order is stored (Auto)\n\n# Test plan\n\n- " + tp + " · e2e · state initialized · proves: stored · covers AC-001\n"
}

// approveStories seeds the parent's managed feature with approved stories.
func approveStories(t *testing.T, db *store.DB, parent string, bodies map[string]string) {
	t.Helper()
	ctx := t.Context()
	mustProgress(t, db.PutManagedFeature(ctx, store.ManagedFeature{ParentTask: parent, Generation: 1, State: "planning", WorkflowVersion: store.WorkflowSeparated}))
	var revisions []store.ApprovedStoryRevision
	n := 0
	for key, body := range bodies {
		n++
		story := store.ManagedStory{ParentTask: parent, Generation: 1, Key: key, IssueNumber: 200 + n, IssueID: int64(7000 + n), State: "planning"}
		mustProgress(t, db.PutManagedStory(ctx, story))
		revisions = append(revisions, store.ApprovedStoryRevision{ManagedStory: story, ParentID: 9, Title: "Title of " + key, Body: body, Hash: strings.Repeat("cd", 32), FetchedAt: implementClock})
	}
	mustProgress(t, db.SetManagedFeatureReady(ctx, parent, 1, true))
	mustProgress(t, db.ApproveManagedStories(ctx, parent, 1, revisions))
}

// validateReportOf loads the Validate test facts of the parent session's graph
// and renders the factory's report facts.
func validateReportOf(t *testing.T, opts Options, instance int64) (ValidateState, string) {
	t.Helper()
	st := ValidateState{InstanceID: instance}
	mustProgress(t, st.loadTestFacts(t.Context(), opts))
	return st, renderValidateFacts(st, nil, nil, validateSummary{}, nil)
}

// TP-020: the rendered Validate report has its own sections for environment
// and pipeline changes and for quarantined tests, and flags an (Auto)
// criterion without a passing test entry.
func TestTP020ValidateReportShowsTestSectionsAndFlagsUnprovedCriteria(t *testing.T) {
	s := newSuiteGit(t)
	session := parentSession(t, s.db)
	if session.TaskRef != implementParent.String() {
		t.Fatalf("session task %q differs from the parent %q", session.TaskRef, implementParent.String())
	}
	parent := session.TaskRef
	s.mergeStory("story-001", "test_tp_010_stores passed", "test_tp_011_cancels failed")
	if outcome, _ := s.runSuite(); outcome != "clean" {
		t.Fatalf("suite = %s", outcome)
	}
	approveStories(t, s.db, parent, map[string]string{"story-001": autoStoryBody("TP-010"), "story-002": autoStoryBody("TP-011")})
	now := time.Now().UTC()
	for _, q := range []store.ImplementQuarantine{
		{Parent: parent, Generation: 1, TestID: "tests::test_old", Issue: "#70", Author: triageAuthor, TriageAttemptID: 3, CreatedAt: now.Add(-10 * 24 * time.Hour)},
		{Parent: parent, Generation: 1, TestID: "tests::test_race", Issue: "#77", Author: triageAuthor, TriageAttemptID: 4, CreatedAt: now.Add(-time.Hour)},
	} {
		_, err := s.db.QuarantineImplementTest(t.Context(), q)
		mustProgress(t, err)
	}
	rt := &implementRuntime{definition: mustCaptureImplement(t)}
	g := newTriageGraph(t, s.db, rt.definition.Profile, session.ID, "tests_due")
	// The test manager's environment needs and the files the test engineer saved.
	g.record("tests_due", "due", nil)
	g.complete(g.start("test_prepare"), "success", answer(nil))
	g.record("test_needs", "recorded", testPrepOutput{Record: testNeedsRecord(1), Generation: 1, Needs: "a postgres copy per story with the initialized seed"})
	g.record("adoption", "adopt", nil)
	g.complete(g.start("test_setup"), "success", answer(nil))
	g.record("test_setup_saved", "saved", testPrepOutput{Record: testsSavedRecord("test_setup", 1), Generation: 1, Files: []string{".litefactory/test-states.yaml", ".github/workflows/ci.yml", "seeds/initialized.sql"}})

	st, report := validateReportOf(t, Options{DB: s.db}, g.instance)
	for _, want := range []string{
		"**Environment and pipeline changes**", "a postgres copy per story", ".litefactory/test-states.yaml", ".github/workflows/ci.yml",
		"**Quarantined tests**", "tests::test_race", "#77", triageAuthor, "active", "tests::test_old", "expired",
		"**Test-proved criteria**", "story-002:AC-001", "no passing test for TP-011",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the Validate report misses %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "story-001:AC-001") || st.Tests.AutoCriteria != 2 || len(st.Tests.Unproved) != 1 {
		t.Fatalf("only story-002's criterion is unproved: %+v\n%s", st.Tests, report)
	}
	envAt, qAt := strings.Index(report, "**Environment and pipeline changes**"), strings.Index(report, "**Quarantined tests**")
	if envAt < 0 || qAt < envAt {
		t.Fatalf("the two sections are separate and ordered:\n%s", report)
	}
}

// TP-X03 (replay of MAR-139): story-001's test passes alone; after
// story-002's merge it turns red and the merge gate stops; triage says
// product_wrong, the fix is saved, the suite is clean, merges restart and
// the Validate report shows the test sections with every (Auto) criterion
// proved.
func TestTPX03CrossStoryRegressionIsTriagedFixedAndReported(t *testing.T) {
	tf := newTriageFlow(t)
	suite := tf.regress()
	outcome, out, note := tf.triage(triageScripts([]string{tf.test})[agentresult.TriageProductWrong], nil)
	if outcome != "product_wrong" || !strings.Contains(note, "story-002") {
		t.Fatalf("triage = %s %+v\n%s", outcome, out, note)
	}
	if got, saved := tf.productFix(map[string]string{"app/main.py": triageMainFixed}); got != "saved" {
		t.Fatalf("product_fix_saved = %s %+v", got, saved)
	}
	rerun := tf.rerunSuite()
	if rerun.State != "clean" || rerun.Commit == suite.Commit {
		t.Fatalf("the suite after the fix = %+v", rerun)
	}
	if got := tf.gate(); got != "open" {
		t.Fatalf("merges restart: gate = %s", got)
	}
	session, err := tf.db.GetSession(t.Context(), tf.coord.req.SessionID)
	mustProgress(t, err)
	approveStories(t, tf.db, session.TaskRef, map[string]string{"story-001": autoStoryBody("TP-010")})
	_, report := validateReportOf(t, tf.opts, tf.graph.instance)
	for _, want := range []string{"**Environment and pipeline changes**", "**Quarantined tests**", "None.", "**Test-proved criteria**", "Every (Auto) criterion has a passing test entry.", short(rerun.Commit)} {
		if !strings.Contains(report, want) {
			t.Errorf("the Validate report misses %q:\n%s", want, report)
		}
	}
	if !strings.Contains(strings.Join(tf.graph.trail, " "), "triage_route:product_wrong product_fix:success product_fix_saved:saved suite_after_merge:clean") {
		t.Fatalf("trail = %v", tf.graph.trail)
	}
}
