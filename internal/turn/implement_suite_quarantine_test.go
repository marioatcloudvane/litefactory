package turn

import (
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// A quarantined test still runs: while the quarantine is active its failure is
// no regression and stops no merge, the gate reopens once every regressed test
// is quarantined, and after the quarantine expires its failure is a
// regression again.
func TestImplementSuiteQuarantineSemantics(t *testing.T) {
	s := newSuiteGit(t)
	now := implementClock
	s.suite.bindings.Now = func() time.Time { return now }
	quarantine := func(test string) {
		t.Helper()
		if _, err := s.db.QuarantineImplementTest(t.Context(), store.ImplementQuarantine{
			Parent: implementParent.String(), Generation: 1, TestID: test, Issue: "#77", Author: triageAuthor,
			Reason: "timing race", TriageAttemptID: 1, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	s.mergeStory("story-001", "t1 passed", "t2 passed")
	if outcome, _ := s.runSuite(); outcome != "clean" {
		t.Fatalf("baseline suite = %s", outcome)
	}
	s.mergeStory("story-002", "t1 flaky", "t2 passed")
	if outcome, _ := s.runSuite(); outcome != "flaky" {
		t.Fatalf("suite with a possibly flaky test = %s, want flaky", outcome)
	}
	quarantine("tests::t1")
	if outcome, out := s.runSuite(); outcome != "clean" || !out.Replayed {
		t.Fatalf("the same head once its flaky test is quarantined = %s %+v, want a clean replay", outcome, out)
	}

	// A regression whose every regressed test is quarantined opens the gate.
	s.mergeStory("story-003", "t1 passed", "t2 failed")
	if outcome, out := s.runSuite(); outcome != "regression" || len(out.Regressions) != 1 {
		t.Fatalf("t2 regression = %s %+v", outcome, out)
	}
	if got := s.gate(); got != "stopped" {
		t.Fatalf("gate before the quarantine = %s, want stopped", got)
	}
	quarantine("tests::t2")
	if got := s.gate(); got != "open" {
		t.Fatalf("gate once every regressed test is quarantined = %s, want open", got)
	}

	// While quarantined, the failure is no regression and names the quarantine.
	s.mergeStory("story-004", "t1 passed", "t2 failed")
	outcome, out := s.runSuite()
	if outcome != "clean" {
		t.Fatalf("suite with a quarantined failure = %s %+v, want clean", outcome, out)
	}
	got := s.tests(out.RunID)["tests::t2"]
	if got.Regression || !strings.HasPrefix(got.Note, "quarantined until ") || !strings.Contains(got.Note, "issue #77") {
		t.Fatalf("stored t2 = %+v", got)
	}

	// Day 8: the quarantine expired; the test stayed tracked through the
	// quarantined baseline, so its failure is a regression again.
	now = now.Add(store.ImplementQuarantineTTL + 24*time.Hour)
	s.pushFeature("results/after-expiry.txt", "t1 passed", "t2 failed")
	if outcome, out := s.runSuite(); outcome != "regression" || len(out.Regressions) != 1 || out.Regressions[0] != "tests::t2" {
		t.Fatalf("suite after the quarantine expired = %s %+v, want a t2 regression", outcome, out)
	}
}

// suiteTests keeps an actively quarantined failure out of the regressions and
// tracks a quarantined test that is missing.
func TestSuiteTestsMarksQuarantinedFailures(t *testing.T) {
	expires := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	q := map[string]store.ImplementQuarantine{"a": {TestID: "a", Issue: "#1", ExpiresAt: expires}, "m": {TestID: "m", Issue: "#2", ExpiresAt: expires}}
	tests := suiteTests(nil, map[string]bool{"a": true, "m": true, "r": true}, q)
	byID := map[string]store.ImplementSuiteTest{}
	for _, tc := range tests {
		byID[tc.TestID] = tc
	}
	if byID["m"].Regression || byID["m"].Note != "quarantined until 2026-12-16T02:00:00Z, issue #2" {
		t.Fatalf("missing quarantined test = %+v", byID["m"])
	}
	if !byID["r"].Regression {
		t.Fatalf("missing tracked test without a quarantine = %+v", byID["r"])
	}
}
