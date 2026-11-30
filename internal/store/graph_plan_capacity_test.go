package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestListDuePlanGraphDispatches(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	ctx := t.Context()
	at := graphTestTime()
	plan, err := db.CreateGraphDefinition(ctx, GraphDefinition{Team: "core", Mode: "plan", ProfileVersion: 1, Path: "core/plan.dot", Digest: strings.Repeat("e", 64), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	park := func(issue int, definition GraphDefinition, due time.Time) GraphDispatch {
		t.Helper()
		s := testSession(t, db, issue)
		i, err := db.CreateGraphInstance(ctx, GraphInstance{SessionID: s.ID, DefinitionID: definition.ID, CurrentNode: "work", StartedAt: at, NextDueAt: at})
		if err != nil {
			t.Fatal(err)
		}
		d, err := db.ParkGraphInstance(ctx, i.ID, "work", due, at)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	park(1, graphTestDefinition(t, db), at)
	older := park(2, plan, at)
	later := park(3, plan, at.Add(time.Minute))
	park(4, plan, at.Add(time.Hour))
	cancelled := park(5, plan, at)
	if err := db.CancelGraphDispatch(ctx, cancelled.ID, "closed", at); err != nil {
		t.Fatal(err)
	}
	got, err := db.ListDuePlanGraphDispatches(ctx, at.Add(time.Minute), 8)
	if err != nil || len(got) != 2 || got[0].ID != older.ID || got[1].ID != later.ID {
		t.Fatalf("due Plans in order: %+v, %v", got, err)
	}
	got, err = db.ListDuePlanGraphDispatches(ctx, at.Add(time.Minute), 1)
	if err != nil || len(got) != 1 || got[0].ID != older.ID {
		t.Fatalf("bounded Plans: %+v, %v", got, err)
	}
	if _, err := db.ListDuePlanGraphDispatches(ctx, at, 0); !errors.Is(err, ErrGraphInvariant) {
		t.Fatalf("invalid limit: %v", err)
	}
}
