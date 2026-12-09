package store

import (
	"errors"
	"testing"
	"time"
)

// TP-018 (store half, "quarantine-clock"): only a triage answer with an
// issue can quarantine; the quarantine holds seven days and is gone on day 8.
func TestTP018QuarantineNeedsTriageAndIssueAndExpiresAfterSevenDays(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	created := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	valid := ImplementQuarantine{Parent: "github:acme/api#1", Generation: 1, TestID: "tests::t2", Issue: "#77", Author: "test-manager", Reason: "race", TriageAttemptID: 5, CreatedAt: created}
	for name, mutate := range map[string]func(*ImplementQuarantine){
		"no triage answer": func(q *ImplementQuarantine) { q.TriageAttemptID = 0 },
		"no issue":         func(q *ImplementQuarantine) { q.Issue = "  " },
		"no author":        func(q *ImplementQuarantine) { q.Author = "" },
		"no test":          func(q *ImplementQuarantine) { q.TestID = "" },
		"no clock":         func(q *ImplementQuarantine) { q.CreatedAt = time.Time{} },
	} {
		q := valid
		mutate(&q)
		if _, err := db.QuarantineImplementTest(ctx, q); !errors.Is(err, ErrQuarantineRefused) {
			t.Errorf("%s: err = %v, want ErrQuarantineRefused", name, err)
		}
	}
	if all, err := db.ListImplementQuarantines(ctx, valid.Parent); err != nil || len(all) != 0 {
		t.Fatalf("refused quarantines are not stored: %+v %v", all, err)
	}
	q, err := db.QuarantineImplementTest(ctx, valid)
	if err != nil || q.ID == 0 || !q.ExpiresAt.Equal(created.Add(7*24*time.Hour)) {
		t.Fatalf("quarantine = %+v %v", q, err)
	}
	day7 := created.Add(7*24*time.Hour - time.Second)
	if active, err := db.ActiveImplementQuarantines(ctx, valid.Parent, day7); err != nil || len(active) != 1 || active[0].TriageAttemptID != 5 || active[0].Issue != "#77" {
		t.Fatalf("active on day 7: %+v %v", active, err)
	}
	day8 := created.Add(8 * 24 * time.Hour)
	if active, err := db.ActiveImplementQuarantines(ctx, valid.Parent, day8); err != nil || len(active) != 0 {
		t.Fatalf("active on day 8: %+v %v", active, err)
	}
	if all, err := db.ListImplementQuarantines(ctx, valid.Parent); err != nil || len(all) != 1 || all[0].Active(day8) {
		t.Fatalf("the expired quarantine stays listed: %+v %v", all, err)
	}
}

// A nightly run keeps its seeds and each failure's seed.
func TestImplementNightlyRunKeepsSeeds(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 9, 2, 5, 0, 0, time.UTC)
	commit := "0123456789012345678901234567890123456789"
	run, err := db.RecordImplementNightlyRun(ctx, ImplementNightlyRun{Parent: "github:acme/api#1", Generation: 1, Commit: commit, Seeds: []int64{11, 12, 13}, State: ImplementNightlyFailed, Reason: "tests failed",
		Failures: []ImplementNightlyFailure{{TestID: "tests::t2", Seed: 12, Status: "failed"}}, StartedAt: at, FinishedAt: at.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.LatestImplementNightlyRun(ctx, "github:acme/api#1", 1)
	if err != nil || got.ID != run.ID || len(got.Seeds) != 3 || got.Seeds[1] != 12 || len(got.Failures) != 1 || got.Failures[0].Seed != 12 {
		t.Fatalf("nightly run = %+v %v", got, err)
	}
	if _, err := db.LatestImplementNightlyRun(ctx, "github:acme/api#1", 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another generation: %v", err)
	}
	if _, err := db.RecordImplementNightlyRun(ctx, ImplementNightlyRun{Parent: "p", Generation: 1, Commit: commit, State: ImplementNightlyClean, StartedAt: at, FinishedAt: at}); err == nil {
		t.Fatal("a nightly run without seeds is refused")
	}
}
