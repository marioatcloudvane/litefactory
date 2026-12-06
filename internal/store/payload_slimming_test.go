package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/planbrief"
)

func slimCount(t *testing.T, db *DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.sql.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Two launches capturing the same team files store each file once and read
// back byte for byte.
func TestCaptureFilesAreStoredOnceByDigest(t *testing.T) {
	db, launch := captureFixture(t)
	launch.Files = []byte(`{"a.md":"QUFBQUFBQUE=","plan.dot":"ZGlncmFwaCB7fQ=="}`)
	first, err := db.AdmitWorkflowLaunch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitWorkflowLaunch(t.Context(), launch); err != nil {
		t.Fatalf("exact replay refused: %v", err)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM payload_blobs`); got != 2 {
		t.Fatalf("blobs = %d, want 2", got)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM research_launch_definitions WHERE length(files)=0 AND files_refs IS NOT NULL`); got != 1 {
		t.Fatalf("launch kept files inline: %d deduplicated rows", got)
	}
	capture, err := db.GetWorkflowCapture(t.Context(), first.LaunchID)
	if err != nil || !bytes.Equal(capture.Files, launch.Files) {
		t.Fatalf("capture files = %s, %v", capture.Files, err)
	}
	files, err := db.ResearchLaunchFiles(t.Context(), first.Instance.ID)
	if err != nil || !bytes.Equal(files, launch.Files) {
		t.Fatalf("launch files = %s, %v", files, err)
	}
}

func planStateWithDrafts(want ...string) planbrief.PlanState {
	state := planbrief.PlanState{SharedRevision: "r1"}
	for i, w := range want {
		key := string(rune('a' + i))
		state.Stories = append(state.Stories, planbrief.PlanStoryState{Key: key, Stage: "draft", Draft: planbrief.PlanDraft{Key: key, Name: "Story " + key, UserStory: planbrief.UserStoryContent{Want: w}}})
	}
	return state
}

// Plan history keeps one copy of an unchanged draft across revisions, and
// Judge still reads every revision in full.
func TestPlanHistoryDeduplicatesUnchangedDrafts(t *testing.T) {
	db := newTestDB(t)
	session := testSession(t, db, 9601)
	state := planStateWithDrafts("first", "second")
	rev, err := db.SavePlanWorkflowState(t.Context(), session.TaskRef, 0, state)
	if err != nil {
		t.Fatal(err)
	}
	state.Stories[1].Draft.UserStory.Want = "second, revised"
	if _, err = db.SavePlanWorkflowState(t.Context(), session.TaskRef, rev, state); err != nil {
		t.Fatal(err)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM plan_workflow_history WHERE parent=?`, session.TaskRef); got != 2 {
		t.Fatalf("history rows = %d, want 2", got)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM payload_blobs`); got != 3 {
		t.Fatalf("draft blobs = %d, want 3 (one unchanged draft shared)", got)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM plan_workflow_history WHERE instr(state_json,'"draft":{')>0`); got != 0 {
		var raw string
		_ = db.sql.QueryRowContext(t.Context(), `SELECT state_json FROM plan_workflow_history LIMIT 1`).Scan(&raw)
		t.Fatalf("history row still holds a full draft: %s", raw)
	}
	sources, err := db.ListJudgeSources(t.Context(), session.TaskRef)
	if err != nil {
		t.Fatal(err)
	}
	var wants []string
	for _, s := range sources {
		var saved planbrief.PlanState
		if s.Kind != "plan" || json.Unmarshal(s.Snapshot, &saved) != nil {
			continue
		}
		for _, story := range saved.Stories {
			wants = append(wants, story.Draft.UserStory.Want)
		}
	}
	if strings.Join(wants, "|") != "first|second|first|second, revised" {
		t.Fatalf("judge read drafts %q", wants)
	}
	// A state without a named draft is not Judge history, as before.
	other := testSession(t, db, 9602)
	if _, err = db.SavePlanWorkflowState(t.Context(), other.TaskRef, 0, planbrief.PlanState{SharedRevision: "r1"}); err != nil {
		t.Fatal(err)
	}
	if got := slimCount(t, db, `SELECT count(*) FROM plan_workflow_history WHERE parent=?`, other.TaskRef); got != 0 {
		t.Fatalf("undrafted state entered history: %d", got)
	}
}

// Rows written before deduplication are converted losslessly by the one-off
// maintenance step, and the history stays immutable afterwards.
func TestCompactStoredPayloadsConvertsLegacyRows(t *testing.T) {
	db, launch := captureFixture(t)
	first, err := db.AdmitWorkflowLaunch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.ExecContext(t.Context(), `UPDATE research_launch_definitions SET files=?,files_refs=NULL WHERE id=?`, launch.Files, first.LaunchID); err != nil {
		t.Fatal(err)
	}
	session := testSession(t, db, 9603)
	legacy, err := json.Marshal(planStateWithDrafts("kept"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.ExecContext(t.Context(), `INSERT INTO plan_workflow_states(parent,revision,state_json) VALUES(?,1,?)`, session.TaskRef, string(legacy)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.ExecContext(t.Context(), `INSERT INTO plan_workflow_history(parent,revision,state_json) VALUES(?,1,?)`, session.TaskRef, string(legacy)); err != nil {
		t.Fatal(err)
	}
	res, err := db.CompactStoredPayloads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if res.PlanHistoryRows != 1 || res.LaunchRows != 1 {
		t.Fatalf("compacted %+v", res)
	}
	capture, err := db.GetWorkflowCapture(t.Context(), first.LaunchID)
	if err != nil || !bytes.Equal(capture.Files, launch.Files) {
		t.Fatalf("capture after compaction = %s, %v", capture.Files, err)
	}
	sources, err := db.ListJudgeSources(t.Context(), session.TaskRef)
	if err != nil || len(sources) != 1 || !strings.Contains(string(sources[0].Snapshot), `"want":"kept"`) {
		t.Fatalf("judge sources after compaction = %+v, %v", sources, err)
	}
	if _, err = db.sql.ExecContext(t.Context(), `UPDATE plan_workflow_history SET state_json='{}' WHERE parent=?`, session.TaskRef); err == nil {
		t.Fatal("Plan history immutability trigger was not restored")
	}
	again, err := db.CompactStoredPayloads(t.Context())
	if err != nil || again.PlanHistoryRows != 0 || again.LaunchRows != 0 {
		t.Fatalf("second compaction = %+v, %v", again, err)
	}
}

func retentionSession(t *testing.T, db *DB, issue int, finished string, retired bool) Session {
	t.Helper()
	s := testSession(t, db, issue)
	expirySeedRun(t, db, s.ID, expirySegment(t, db, s), 1, finished)
	if retired {
		id, err := db.RecordRetirementIntent(t.Context(), RetirementIntent{SessionID: s.ID, SweepID: "sweep", Kind: "worktree", Resource: "/wt/" + s.TaskRef, Action: "remove", ObservedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if err = db.RecordRetirementOutcome(t.Context(), id, "already_absent", "gone", false); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func seedJudgeRequest(t *testing.T, db *DB, s Session, comment string, report any) int64 {
	t.Helper()
	evidence := `{"commit":"abc","evidence":[{"id":"source","digest":"d1"}],"contents":{"code:a.go":"` + strings.Repeat("x", 4096) + `"},"comments":{"c":"long"},"source":"body"}`
	res, err := db.sql.ExecContext(t.Context(), `INSERT INTO judge_requests(task,ticket_key,comment_id,session_id,trigger_comment_id,source_json,configuration,evidence,report,created_at) VALUES(?,?,?,?,1,'{}','{}',?,?,'2026-01-01T00:00:00.000Z')`, s.TaskRef, s.TaskRef, comment, s.ID, []byte(evidence), report)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// Retention thins only judge evidence of closed, retired tasks past the cutoff
// whose report is saved, keeps the row and its evidence index, and runs once.
func TestPrunePayloadsThinsOnlyRetiredOldTasks(t *testing.T) {
	db := newTestDB(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := retentionSession(t, db, 9701, "2026-10-01T00:00:00.000Z", true)
	recent := retentionSession(t, db, 9702, "2026-11-25T00:00:00.000Z", true)
	open := retentionSession(t, db, 9703, "2026-10-01T00:00:00.000Z", false)
	pruned := seedJudgeRequest(t, db, old, "1", []byte(`{"ok":true}`))
	unreported := seedJudgeRequest(t, db, old, "2", nil)
	kept := []int64{seedJudgeRequest(t, db, recent, "3", []byte(`{}`)), seedJudgeRequest(t, db, open, "4", []byte(`{}`)), unreported}

	res, err := db.PrunePayloads(t.Context(), now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if res.JudgeRequests != 1 || res.BytesFreed < 4000 {
		t.Fatalf("pruned %+v", res)
	}
	got, err := db.GetJudgeRequest(t.Context(), pruned)
	if err != nil {
		t.Fatal(err)
	}
	var thin map[string]json.RawMessage
	if err = json.Unmarshal(got.Evidence, &thin); err != nil {
		t.Fatal(err)
	}
	if thin["contents"] != nil || thin["comments"] != nil || thin["source"] != nil || thin["evidence"] == nil || thin["commit"] == nil || thin[prunedDigestKey] == nil || string(got.Report) != `{"ok":true}` {
		t.Fatalf("thinned evidence = %s", got.Evidence)
	}
	for _, id := range kept {
		if slimCount(t, db, `SELECT count(*) FROM judge_requests WHERE id=? AND evidence_pruned_at IS NULL AND length(evidence)>4096`, id) != 1 {
			t.Fatalf("judge request %d was pruned", id)
		}
	}
	if again, err := db.PrunePayloads(t.Context(), now.AddDate(0, 0, -30)); err != nil || again.JudgeRequests != 0 {
		t.Fatalf("second pass = %+v, %v", again, err)
	}
	// Evidence stays immutable outside the one prune transition.
	if _, err = db.sql.ExecContext(t.Context(), `UPDATE judge_requests SET evidence=x'7b7d' WHERE id=?`, kept[0]); err == nil {
		t.Fatal("unpruned evidence changed")
	}
	if _, err = db.sql.ExecContext(t.Context(), `UPDATE judge_requests SET evidence=x'7b7d',evidence_pruned_at='x' WHERE id=?`, pruned); err == nil {
		t.Fatal("pruned evidence changed twice")
	}
	if _, err = db.sql.ExecContext(t.Context(), `UPDATE judge_requests SET evidence=x'7b7d',evidence_pruned_at='x' WHERE id=?`, unreported); err == nil {
		t.Fatal("evidence of an unreported request was pruned")
	}
}

func TestThinJSONObjectKeepsDigestOfOriginal(t *testing.T) {
	raw := []byte(`{"keep":1,"drop":"big"}`)
	thin, err := thinJSONObject(raw, []string{"drop"})
	if err != nil {
		t.Fatal(err)
	}
	if string(thin) != `{"keep":1,"pruned_digest":"`+blobDigest(raw)+`"}` {
		t.Fatalf("thin = %s", thin)
	}
}

// A shipping waiver is stored once (no duplicate request copy), reads back
// unchanged, and retention later thins its evidence copy.
func TestShippingWaiverStoredOnceAndThinnedAfterRetirement(t *testing.T) {
	db, launch := captureFixture(t)
	admitted, err := db.AdmitWorkflowLaunch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.GetSession(t.Context(), launch.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("a", 40)
	w := ValidateShipWaiver{Task: s.TaskRef, InstanceID: admitted.Instance.ID, TestedCommit: commit, DeliveryCommit: commit, EvidenceRevision: "e1", ActorID: 1, CommentID: 7, Reason: "ok", CreatedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Evidence: json.RawMessage(`{"report":"` + strings.Repeat("y", 2048) + `"}`)}
	if err = db.RetainValidateShipWaiver(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if err = db.RetainValidateShipWaiver(t.Context(), w); err != nil {
		t.Fatalf("exact replay refused: %v", err)
	}
	if slimCount(t, db, `SELECT count(*) FROM owner_exceptions WHERE request_json=''`) != 1 {
		t.Fatal("waiver request stored twice")
	}
	got, err := db.LatestValidateShipWaiver(t.Context(), admitted.Instance.ID)
	if err != nil || string(got.Evidence) != string(w.Evidence) {
		t.Fatalf("waiver = %+v, %v", got, err)
	}
	exception, err := db.GetOwnerException(t.Context(), s.TaskRef, 7)
	if err != nil || exception.RequestJSON != exception.ExpansionJSON {
		t.Fatalf("owner exception request not restored: %v", err)
	}
	expirySeedRun(t, db, s.ID, expirySegment(t, db, s), 1, "2026-09-01T00:00:00.000Z")
	id, err := db.RecordRetirementIntent(t.Context(), RetirementIntent{SessionID: s.ID, SweepID: "sweep", Kind: "local_branch", Resource: "lf/x", Action: "remove", ObservedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.RecordRetirementOutcome(t.Context(), id, "removed", "gone", false); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	res, err := db.PrunePayloads(t.Context(), cutoff)
	if err != nil || res.Waivers != 1 {
		t.Fatalf("pruned %+v, %v", res, err)
	}
	got, err = db.LatestValidateShipWaiver(t.Context(), admitted.Instance.ID)
	if err != nil || got.Reason != "ok" || !strings.Contains(string(got.Evidence), prunedDigestKey) || strings.Contains(string(got.Evidence), "yyyy") {
		t.Fatalf("thinned waiver = %+v, %v", got, err)
	}
	if again, err := db.PrunePayloads(t.Context(), cutoff); err != nil || again.Waivers != 0 {
		t.Fatalf("second pass = %+v, %v", again, err)
	}
}
