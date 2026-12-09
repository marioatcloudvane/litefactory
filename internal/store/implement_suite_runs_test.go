package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestImplementSuiteRunsRecordAndRead(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	commit := strings.Repeat("a", 40)
	if _, err := db.LatestImplementSuiteRun(ctx, "p", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("latest of none = %v", err)
	}
	first, err := db.RecordImplementSuiteRun(ctx, ImplementSuiteRun{Parent: "p", Generation: 1, Commit: commit, StoryKey: "story-001", Seed: 42, State: ImplementSuiteClean, StartedAt: at, FinishedAt: at},
		[]ImplementSuiteTest{{TestID: "a::t1", Status: ImplementTestPassed}, {TestID: "a::t2", Status: ImplementTestFailed, RerunStatus: ImplementTestPassed, Note: "possibly flaky"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.RecordImplementSuiteRun(ctx, ImplementSuiteRun{Parent: "p", Generation: 1, Commit: strings.Repeat("b", 40), Seed: 7, Reran: true, State: ImplementSuiteRegression, Reason: "r", BaselineRunID: first.ID, StartedAt: at, FinishedAt: at},
		[]ImplementSuiteTest{{TestID: "a::t1", Status: ImplementTestMissing, RerunStatus: ImplementTestMissing, Regression: true}})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := db.LatestImplementSuiteRun(ctx, "p", 1)
	if err != nil || latest.ID != second.ID || !latest.Reran || latest.BaselineRunID != first.ID || latest.Seed != 7 || latest.State != ImplementSuiteRegression {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	clean, err := db.LatestCleanImplementSuiteRun(ctx, "p", 1)
	if err != nil || clean.ID != first.ID || clean.StoryKey != "story-001" || clean.Seed != 42 {
		t.Fatalf("clean = %+v, %v", clean, err)
	}
	if ok, err := db.ImplementSuiteRunOnCommit(ctx, "p", 1, commit); err != nil || !ok {
		t.Fatalf("on commit = %v, %v", ok, err)
	}
	if ok, err := db.ImplementSuiteRunOnCommit(ctx, "p", 2, commit); err != nil || ok {
		t.Fatalf("other generation = %v, %v", ok, err)
	}
	tests, err := db.ImplementSuiteTests(ctx, first.ID)
	want := []ImplementSuiteTest{{TestID: "a::t1", Status: ImplementTestPassed}, {TestID: "a::t2", Status: ImplementTestFailed, RerunStatus: ImplementTestPassed, Note: "possibly flaky"}}
	if err != nil || !reflect.DeepEqual(tests, want) || !tests[1].Green() {
		t.Fatalf("tests = %+v, %v", tests, err)
	}
	if err := db.MarkImplementSuiteReported(ctx, second.ID, at); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkImplementSuiteReported(ctx, second.ID, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetImplementSuiteRun(ctx, second.ID); err != nil || !got.ReportedAt.Equal(at) {
		t.Fatalf("reported = %+v, %v", got, err)
	}
	if err := db.MarkImplementSuiteReported(ctx, 999, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mark unknown = %v", err)
	}
}

func TestImplementSuiteRunsRefuseInvalidInput(t *testing.T) {
	db := newTestDB(t)
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	good := ImplementSuiteRun{Parent: "p", Generation: 1, Commit: strings.Repeat("a", 40), State: ImplementSuiteClean, StartedAt: at, FinishedAt: at}
	for name, c := range map[string]struct {
		run   ImplementSuiteRun
		tests []ImplementSuiteTest
	}{
		"short commit":   {run: func() ImplementSuiteRun { r := good; r.Commit = "abc"; return r }()},
		"unknown state":  {run: func() ImplementSuiteRun { r := good; r.State = "passed"; return r }()},
		"no parent":      {run: func() ImplementSuiteRun { r := good; r.Parent = ""; return r }()},
		"repeated test":  {run: good, tests: []ImplementSuiteTest{{TestID: "x", Status: ImplementTestPassed}, {TestID: "x", Status: ImplementTestPassed}}},
		"unknown status": {run: good, tests: []ImplementSuiteTest{{TestID: "x", Status: "green"}}},
	} {
		if _, err := db.RecordImplementSuiteRun(t.Context(), c.run, c.tests); err == nil {
			t.Errorf("%s: recorded", name)
		}
	}
}
