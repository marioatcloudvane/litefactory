package turn

import (
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// The nightly run waits for the first story merge, then runs once per nightly
// slot: never on the first wake of a job that has merged nothing.
func TestTP019NightlyDueWaitsForAMergeAndRunsOncePerNight(t *testing.T) {
	s := newSuiteGit(t)
	parent := s.auth.Parent.String()
	mustProgress(t, s.db.PutManagedFeature(t.Context(), store.ManagedFeature{ParentTask: parent, Generation: 1, State: "planning"}))
	mustProgress(t, s.db.CompareManagedFeature(t.Context(), store.ManagedFeature{ParentTask: parent, Generation: 1, State: "implementing"}, "planning"))
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	s.suite.bindings.Now = func() time.Time { return now }

	var out implementNightlyDueOutput
	if got := s.step("nightly_due", s.suite.nightlyDue, &out); got != "done" {
		t.Fatalf("before any merge: nightly_due = %s %+v", got, out)
	}

	s.mergeStory("story-001", "t1 passed")
	if got, _ := s.runSuite(); got != "clean" {
		t.Fatalf("suite = %s", got)
	}
	_, err := s.db.RecordImplementNightlyRun(t.Context(), store.ImplementNightlyRun{
		Parent: parent, Generation: 1, Commit: s.remoteFeature(), Seeds: []int64{1, 2, 3}, State: store.ImplementNightlyClean,
		StartedAt: now.Add(-25 * time.Hour), FinishedAt: now.Add(-24 * time.Hour),
	})
	mustProgress(t, err)
	if got := s.step("nightly_due", s.suite.nightlyDue, &out); got != "due" {
		t.Fatalf("last night's slot passed: nightly_due = %s %+v", got, out)
	}
	_, err = s.db.RecordImplementNightlyRun(t.Context(), store.ImplementNightlyRun{
		Parent: parent, Generation: 1, Commit: s.remoteFeature(), Seeds: []int64{4, 5, 6}, State: store.ImplementNightlyClean,
		StartedAt: now.Add(-30 * time.Minute), FinishedAt: now.Add(-10 * time.Minute),
	})
	mustProgress(t, err)
	if got := s.step("nightly_due", s.suite.nightlyDue, &out); got != "done" {
		t.Fatalf("tonight's run already started: nightly_due = %s %+v", got, out)
	}
}
