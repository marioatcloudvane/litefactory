package store

import (
	"fmt"
	"strings"
	"testing"
)

// saveJudgeResult records one accepted research or Plan result for a ticket.
func saveJudgeResult(t *testing.T, db *DB, session Session, mode string, trigger int64, snapshot string) {
	t.Helper()
	binding, err := db.BindResultAttempt(t.Context(), resultRun(t, db, session, mode, fmt.Sprintf("%s-%d", mode, trigger), trigger))
	if err != nil {
		t.Fatal(err)
	}
	record := resultRecord(binding, fmt.Sprintf("%s-%d", mode, trigger), 0)
	record.Snapshot = []byte(snapshot)
	if _, err = db.RecordResult(t.Context(), record); err != nil {
		t.Fatal(err)
	}
}

// #1606: a one-plan Plan (payload plan.storyplan, #1603) saved after research
// is the source /judge challenges by default, not the earlier research result.
func TestJudgeDefaultSourceIsOnePlanPlanAfterResearch(t *testing.T) {
	db := newTestDB(t)
	session := testSession(t, db, 1606)
	saveJudgeResult(t, db, session, "research", 1, `{"result":{"outcome":"completed","payload":{"research":{"findings":["research finding"]}}}}`)
	saveJudgeResult(t, db, session, "plan", 2, `{"result":{"outcome":"completed","payload":{"plan":{"storyplan":{"stories":[{"key":"story-001","name":"Plan story","user_story":{"want":"judge the latest plan"},"tests":[{"id":"TP-001"}]}]}}}}}`)

	source, err := db.ResolveJudgeSource(t.Context(), session.TaskRef, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source.Snapshot), `"storyplan"`) {
		t.Fatalf("default judge source is not the one-plan Plan: %s", source.Snapshot)
	}
}

func TestJudgeOnePlanPlanEligibilityRequiresSubstantiveStory(t *testing.T) {
	for _, test := range []struct {
		payload  string
		eligible bool
	}{
		{`{"storyplan":{"stories":[]}}`, false},
		{`{"storyplan":{"stories":[{"key":"story-001"}]}}`, false},
		{`{"storyplan":{"stories":[{"key":"story-001","name":"Plan story","user_story":{"want":"judge the plan"}}]}}`, true},
	} {
		raw := []byte(`{"result":{"outcome":"completed","payload":{"plan":` + test.payload + `}}}`)
		if got := judgeSubstantive(raw, "plan"); got != test.eligible {
			t.Fatalf("eligible=%v want %v for %s", got, test.eligible, test.payload)
		}
	}
}
