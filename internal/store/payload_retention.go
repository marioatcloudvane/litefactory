package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Payload retention keeps every row and thins only the heavy payloads nothing
// reads again once a task is closed and retired: the pinned evidence of a judge
// request whose report is saved, and the evidence copy inside a Validate
// shipping waiver. The replacement keeps the small fields and the sha256 of
// what was removed, so history and audit still show what was judged or waived.
// Meter tables are never touched.

// prunedDigestKey marks a payload that retention thinned.
const prunedDigestKey = "pruned_digest"

// judgeEvidenceHeavy are the judge evidence fields that hold file, comment and
// source bodies. The evidence index with each item's digest stays.
var judgeEvidenceHeavy = []string{"contents", "comments", "source"}

// PayloadPruneResult counts one retention pass.
type PayloadPruneResult struct {
	JudgeRequests int
	Waivers       int
	BytesFreed    int64
}

// retiredTasksSQL selects the task refs of families whose issue closure was
// confirmed by retirement (every recorded worktree/branch intent removed or
// already absent), with no lock, no running session and no run that finished
// after :cutoff or has not finished. Child stories follow their parent owner.
const retiredTasksSQL = `WITH owners(id, task_ref, repo_id) AS (
  SELECT s.id, s.task_ref, s.repo_id FROM sessions s
  WHERE EXISTS(SELECT 1 FROM retirement_intents i WHERE i.session_id=s.id)
    AND NOT EXISTS(SELECT 1 FROM retirement_intents i WHERE i.session_id=s.id AND i.outcome NOT IN ('removed','already_absent'))),
family(owner, id, task_ref) AS (
  SELECT o.id, o.id, o.task_ref FROM owners o
  UNION SELECT o.id, c.id, c.task_ref FROM owners o JOIN managed_stories m ON m.parent_task=o.task_ref JOIN sessions c ON c.repo_id=o.repo_id AND c.issue_number=m.issue_number),
busy(owner) AS (
  SELECT f.owner FROM family f JOIN sessions s ON s.id=f.id WHERE COALESCE(s.lock_owner,'')<>'' OR s.state='running'
  UNION SELECT f.owner FROM family f JOIN runs r ON r.session_id=f.id WHERE r.finished_at IS NULL OR r.finished_at>:cutoff),
retired(task_ref) AS (SELECT DISTINCT task_ref FROM family WHERE owner NOT IN (SELECT owner FROM busy)) `

// PrunePayloads thins heavy payloads of tasks closed and retired before cutoff.
// It is idempotent: thinned rows are skipped on the next pass.
func (db *DB) PrunePayloads(ctx context.Context, cutoff time.Time) (PayloadPruneResult, error) {
	var out PayloadPruneResult
	at := FormatTime(cutoff)
	judges, err := db.idsFor(ctx, retiredTasksSQL+`SELECT id FROM judge_requests WHERE task IN (SELECT task_ref FROM retired) AND report IS NOT NULL AND evidence_pruned_at IS NULL ORDER BY id`, sql.Named("cutoff", at))
	if err != nil {
		return out, fmt.Errorf("select retired judge requests: %w", err)
	}
	for _, id := range judges {
		freed, err := db.pruneJudgeEvidence(ctx, id)
		if err != nil {
			return out, err
		}
		out.JudgeRequests++
		out.BytesFreed += freed
	}
	waivers, err := db.idsFor(ctx, retiredTasksSQL+`SELECT id FROM owner_exceptions WHERE parent_task IN (SELECT task_ref FROM retired) AND validate_instance_id IS NOT NULL AND json_valid(expansion_json) AND json_type(expansion_json,'$.evidence.`+prunedDigestKey+`') IS NULL ORDER BY id`, sql.Named("cutoff", at))
	if err != nil {
		return out, fmt.Errorf("select retired waivers: %w", err)
	}
	for _, id := range waivers {
		freed, err := db.pruneWaiverEvidence(ctx, id)
		if err != nil {
			return out, err
		}
		out.Waivers++
		out.BytesFreed += freed
	}
	return out, nil
}

func (db *DB) idsFor(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		ids = append(ids, id)
	}
	return ids, errors.Join(rows.Err(), rows.Close())
}

// thinJSONObject drops the named fields of a JSON object and records the
// sha256 of the original bytes. A value that is not an object becomes just the
// digest.
func thinJSONObject(raw []byte, drop []string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		fields = map[string]json.RawMessage{}
	}
	for _, name := range drop {
		delete(fields, name)
	}
	fields[prunedDigestKey], _ = json.Marshal(blobDigest(raw))
	return json.Marshal(fields)
}

func (db *DB) pruneJudgeEvidence(ctx context.Context, id int64) (int64, error) {
	var freed int64
	err := db.withTx(ctx, func(tx *sql.Tx) error {
		var evidence []byte
		if err := tx.QueryRowContext(ctx, `SELECT evidence FROM judge_requests WHERE id=? AND report IS NOT NULL AND evidence_pruned_at IS NULL`, id).Scan(&evidence); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		thin, err := thinJSONObject(evidence, judgeEvidenceHeavy)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE judge_requests SET evidence=?,evidence_pruned_at=? WHERE id=?`, thin, FormatTime(nowUTC()), id); err != nil {
			return fmt.Errorf("prune judge evidence %d: %w", id, err)
		}
		freed = int64(len(evidence) - len(thin))
		return nil
	})
	return freed, err
}

func (db *DB) pruneWaiverEvidence(ctx context.Context, id int64) (int64, error) {
	var freed int64
	err := db.withTx(ctx, func(tx *sql.Tx) error {
		var request, expansion string
		if err := tx.QueryRowContext(ctx, `SELECT request_json,expansion_json FROM owner_exceptions WHERE id=?`, id).Scan(&request, &expansion); err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(expansion), &fields); err != nil {
			return fmt.Errorf("waiver %d expansion: %w", id, err)
		}
		// The evidence copy is replaced whole by its digest; the waiver's
		// commits, revisions, blockers, actor and reason stay.
		thin, err := json.Marshal(map[string]string{prunedDigestKey: blobDigest(fields["evidence"])})
		if err != nil {
			return err
		}
		fields["evidence"] = thin
		raw, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE owner_exceptions SET request_json='',expansion_json=? WHERE id=?`, string(raw), id); err != nil {
			return fmt.Errorf("prune waiver %d: %w", id, err)
		}
		freed = int64(len(request) + len(expansion) - len(raw))
		return nil
	})
	return freed, err
}

// PayloadCompactResult counts the one-off conversion of rows written before
// payload_blobs existed.
type PayloadCompactResult struct {
	PlanHistoryRows int
	LaunchRows      int
	WaiverRows      int
	BytesFreed      int64
}

// CompactStoredPayloads converts existing rows to the deduplicated form new
// writes already use: Plan history drafts and captured launch files move into
// payload_blobs, and Validate shipping waivers drop their duplicate request
// copy. Each conversion is verified to read back identically before it is
// written. It is a maintenance step for a stopped daemon: the Plan history
// immutability trigger is lifted only inside its own transaction.
func (db *DB) CompactStoredPayloads(ctx context.Context) (PayloadCompactResult, error) {
	var out PayloadCompactResult
	err := db.withTx(ctx, func(tx *sql.Tx) error {
		var trigger string
		if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='trigger' AND name='plan_workflow_history_immutable'`).Scan(&trigger); err != nil {
			return fmt.Errorf("read Plan history trigger: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TRIGGER plan_workflow_history_immutable`); err != nil {
			return err
		}
		if err := compactPlanHistoryTx(ctx, tx, &out); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, trigger); err != nil {
			return fmt.Errorf("restore Plan history trigger: %w", err)
		}
		if err := compactLaunchFilesTx(ctx, tx, &out); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE owner_exceptions SET request_json='' WHERE validate_instance_id IS NOT NULL AND request_json<>'' AND request_json=expansion_json`)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		out.WaiverRows = int(n)
		return err
	})
	return out, err
}

func compactPlanHistoryTx(ctx context.Context, tx *sql.Tx, out *PayloadCompactResult) error {
	type row struct {
		rowid int64
		raw   []byte
	}
	rows, err := tx.QueryContext(ctx, `SELECT rowid,state_json FROM plan_workflow_history WHERE instr(state_json,'"`+planDraftRefKey+`"')=0 ORDER BY rowid`)
	if err != nil {
		return err
	}
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.rowid, &r.raw); err != nil {
			return errors.Join(err, rows.Close())
		}
		todo = append(todo, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	blobs := newBlobCache(tx)
	for _, r := range todo {
		compact, err := compactPlanState(ctx, tx, r.raw)
		if err != nil || len(compact) >= len(r.raw) {
			continue
		}
		back, err := expandPlanState(ctx, blobs, compact)
		if err != nil {
			return err
		}
		if !sameJSON(back, r.raw) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plan_workflow_history SET state_json=? WHERE rowid=?`, string(compact), r.rowid); err != nil {
			return err
		}
		out.PlanHistoryRows++
		out.BytesFreed += int64(len(r.raw) - len(compact))
	}
	return nil
}

func compactLaunchFilesTx(ctx context.Context, tx *sql.Tx, out *PayloadCompactResult) error {
	var ids []int64
	rows, err := tx.QueryContext(ctx, `SELECT id FROM research_launch_definitions WHERE files_refs IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return errors.Join(err, rows.Close())
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		var files []byte
		var digest sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT files,files_digest FROM research_launch_definitions WHERE id=?`, id).Scan(&files, &digest); err != nil {
			return err
		}
		manifest, ok, err := splitCaptureFiles(ctx, tx, files)
		if err != nil {
			return err
		}
		if !ok || (digest.Valid && digest.String != captureBytesDigest(files)) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE research_launch_definitions SET files=?,files_refs=? WHERE id=?`, []byte{}, manifest, id); err != nil {
			return err
		}
		out.LaunchRows++
		out.BytesFreed += int64(len(files) - len(manifest))
	}
	return nil
}

// sameJSON reports whether two JSON documents hold the same value.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, errA := json.Marshal(x)
	jb, errB := json.Marshal(y)
	return errA == nil && errB == nil && string(ja) == string(jb)
}
