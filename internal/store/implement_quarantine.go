package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ImplementQuarantineTTL is how long a quarantine holds. After it the test
// counts again.
const ImplementQuarantineTTL = 7 * 24 * time.Hour

// ErrQuarantineRefused is returned for a quarantine without an issue, an
// author, a test or the triage answer it comes from.
var ErrQuarantineRefused = errors.New("store: quarantine refused")

// ImplementQuarantine is one flaky test the test manager quarantined from a
// triage answer. The test still runs; while the quarantine is active its
// failure does not stop merges.
type ImplementQuarantine struct {
	ID         int64
	Parent     string
	Generation int64
	TestID     string
	Issue      string
	Author     string
	Reason     string
	// TriageAttemptID is the graph node attempt of the triage answer.
	TriageAttemptID int64
	CreatedAt       time.Time
	// ExpiresAt is set by the store: CreatedAt plus ImplementQuarantineTTL.
	ExpiresAt time.Time
}

// Active reports whether the quarantine holds at now.
func (q ImplementQuarantine) Active(now time.Time) bool { return q.ExpiresAt.After(now) }

const implementQuarantineColumns = `id,parent,generation,test_id,issue,author,reason,triage_attempt_id,created_at,expires_at`

// QuarantineImplementTest records a quarantine that expires seven days after
// CreatedAt. It refuses one without an issue, an author, a test id, a triage
// answer or a creation time.
func (db *DB) QuarantineImplementTest(ctx context.Context, q ImplementQuarantine) (ImplementQuarantine, error) {
	q.Issue, q.Author = strings.TrimSpace(q.Issue), strings.TrimSpace(q.Author)
	if q.Parent == "" || q.Generation < 1 || q.TestID == "" || len(q.TestID) > MaxImplementSuiteTestID || q.Issue == "" || q.Author == "" ||
		q.TriageAttemptID < 1 || q.CreatedAt.IsZero() || len(q.Issue) > 500 || len(q.Author) > 200 || len(q.Reason) > maxImplementSuiteText {
		return ImplementQuarantine{}, ErrQuarantineRefused
	}
	q.ExpiresAt = q.CreatedAt.Add(ImplementQuarantineTTL)
	res, err := db.sql.ExecContext(ctx, `INSERT INTO implement_quarantines(parent,generation,test_id,issue,author,reason,triage_attempt_id,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		q.Parent, q.Generation, q.TestID, q.Issue, q.Author, q.Reason, q.TriageAttemptID, FormatTime(q.CreatedAt), FormatTime(q.ExpiresAt))
	if err != nil {
		return ImplementQuarantine{}, fmt.Errorf("store: record implement quarantine: %w", err)
	}
	if q.ID, err = res.LastInsertId(); err != nil {
		return ImplementQuarantine{}, err
	}
	return q, nil
}

// ActiveImplementQuarantines lists the quarantines of a parent that hold at
// now, ordered by test id.
func (db *DB) ActiveImplementQuarantines(ctx context.Context, parent string, now time.Time) ([]ImplementQuarantine, error) {
	all, err := db.queryImplementQuarantines(ctx, `SELECT `+implementQuarantineColumns+` FROM implement_quarantines WHERE parent=? ORDER BY test_id,id`, parent)
	if err != nil {
		return nil, err
	}
	var out []ImplementQuarantine
	for _, q := range all {
		if q.Active(now) {
			out = append(out, q)
		}
	}
	return out, nil
}

// ListImplementQuarantines lists every quarantine of a parent, newest first.
func (db *DB) ListImplementQuarantines(ctx context.Context, parent string) ([]ImplementQuarantine, error) {
	return db.queryImplementQuarantines(ctx, `SELECT `+implementQuarantineColumns+` FROM implement_quarantines WHERE parent=? ORDER BY id DESC`, parent)
}

func (db *DB) queryImplementQuarantines(ctx context.Context, query string, args ...any) ([]ImplementQuarantine, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list implement quarantines: %w", err)
	}
	defer rows.Close()
	var out []ImplementQuarantine
	for rows.Next() {
		var q ImplementQuarantine
		var created, expires string
		if err := rows.Scan(&q.ID, &q.Parent, &q.Generation, &q.TestID, &q.Issue, &q.Author, &q.Reason, &q.TriageAttemptID, &created, &expires); err != nil {
			return nil, fmt.Errorf("store: read implement quarantine: %w", err)
		}
		if q.CreatedAt, err = ParseTime(created); err != nil {
			return nil, err
		}
		if q.ExpiresAt, err = ParseTime(expires); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// Nightly run states.
const (
	ImplementNightlyClean  = "clean"
	ImplementNightlyFailed = "failed"
)

// maxImplementNightlyFailures bounds the failures one nightly run keeps.
const maxImplementNightlyFailures = 1000

// ImplementNightlyFailure is one failing test of a nightly run, with the seed
// it failed under.
type ImplementNightlyFailure struct {
	TestID  string `json:"test_id"`
	Seed    int64  `json:"seed"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// ImplementNightlyRun is one nightly full-suite run of a feature head with
// several random-order seeds.
type ImplementNightlyRun struct {
	ID         int64
	Parent     string
	Generation int64
	Commit     string
	Seeds      []int64
	State      string
	Reason     string
	Failures   []ImplementNightlyFailure
	StartedAt  time.Time
	FinishedAt time.Time
}

const implementNightlyColumns = `id,parent,generation,commit_sha,seeds,state,reason,failures,started_at,finished_at`

// RecordImplementNightlyRun stores one finished nightly run.
func (db *DB) RecordImplementNightlyRun(ctx context.Context, run ImplementNightlyRun) (ImplementNightlyRun, error) {
	if run.Parent == "" || run.Generation < 1 || len(run.Commit) != 40 && len(run.Commit) != 64 || len(run.Seeds) == 0 ||
		run.State != ImplementNightlyClean && run.State != ImplementNightlyFailed || run.StartedAt.IsZero() || run.FinishedAt.IsZero() ||
		len(run.Reason) > maxImplementSuiteText || len(run.Failures) > maxImplementNightlyFailures {
		return ImplementNightlyRun{}, errors.New("store: invalid implement nightly run")
	}
	for _, f := range run.Failures {
		if f.TestID == "" || len(f.TestID) > MaxImplementSuiteTestID || f.Status == "" || len(f.Message) > maxImplementSuiteText {
			return ImplementNightlyRun{}, fmt.Errorf("store: invalid implement nightly failure %q", f.TestID)
		}
	}
	seeds, err := json.Marshal(run.Seeds)
	if err != nil {
		return ImplementNightlyRun{}, err
	}
	failures := []byte("[]")
	if len(run.Failures) > 0 {
		if failures, err = json.Marshal(run.Failures); err != nil {
			return ImplementNightlyRun{}, err
		}
	}
	res, err := db.sql.ExecContext(ctx, `INSERT INTO implement_nightly_runs(parent,generation,commit_sha,seeds,state,reason,failures,started_at,finished_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		run.Parent, run.Generation, run.Commit, string(seeds), run.State, run.Reason, string(failures), FormatTime(run.StartedAt), FormatTime(run.FinishedAt))
	if err != nil {
		return ImplementNightlyRun{}, fmt.Errorf("store: record implement nightly run: %w", err)
	}
	if run.ID, err = res.LastInsertId(); err != nil {
		return ImplementNightlyRun{}, err
	}
	return run, nil
}

// LatestImplementNightlyRun returns the newest nightly run of a parent's
// generation, or ErrNotFound.
func (db *DB) LatestImplementNightlyRun(ctx context.Context, parent string, generation int64) (ImplementNightlyRun, error) {
	return scanImplementNightlyRun(db.sql.QueryRowContext(ctx, `SELECT `+implementNightlyColumns+` FROM implement_nightly_runs WHERE parent=? AND generation=? ORDER BY id DESC LIMIT 1`, parent, generation))
}

// GetImplementNightlyRun returns one nightly run, or ErrNotFound.
func (db *DB) GetImplementNightlyRun(ctx context.Context, id int64) (ImplementNightlyRun, error) {
	return scanImplementNightlyRun(db.sql.QueryRowContext(ctx, `SELECT `+implementNightlyColumns+` FROM implement_nightly_runs WHERE id=?`, id))
}

func scanImplementNightlyRun(row scanner) (ImplementNightlyRun, error) {
	var out ImplementNightlyRun
	var seeds, failures, started, finished string
	if err := row.Scan(&out.ID, &out.Parent, &out.Generation, &out.Commit, &seeds, &out.State, &out.Reason, &failures, &started, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ImplementNightlyRun{}, ErrNotFound
		}
		return ImplementNightlyRun{}, fmt.Errorf("store: read implement nightly run: %w", err)
	}
	if err := json.Unmarshal([]byte(seeds), &out.Seeds); err != nil {
		return ImplementNightlyRun{}, fmt.Errorf("store: read implement nightly seeds: %w", err)
	}
	if err := json.Unmarshal([]byte(failures), &out.Failures); err != nil {
		return ImplementNightlyRun{}, fmt.Errorf("store: read implement nightly failures: %w", err)
	}
	var err error
	if out.StartedAt, err = ParseTime(started); err != nil {
		return ImplementNightlyRun{}, err
	}
	if out.FinishedAt, err = ParseTime(finished); err != nil {
		return ImplementNightlyRun{}, err
	}
	return out, nil
}
