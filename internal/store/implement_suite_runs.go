package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Implement suite run states.
const (
	ImplementSuiteClean      = "clean"
	ImplementSuiteRegression = "regression"
)

// Implement suite test states. Missing marks a test that was green in the
// baseline and is absent from the run.
const (
	ImplementTestPassed  = "passed"
	ImplementTestFailed  = "failed"
	ImplementTestError   = "error"
	ImplementTestSkipped = "skipped"
	ImplementTestMissing = "missing"
)

// Bounds of one recorded Implement suite run.
const (
	MaxImplementSuiteTests  = 100000
	MaxImplementSuiteTestID = 2048
	maxImplementSuiteText   = 4096
)

// ImplementSuiteRun is one finished full suite run on the feature branch of a
// parent's generation.
type ImplementSuiteRun struct {
	ID         int64
	Parent     string
	Generation int64
	Commit     string
	// StoryKey is the story whose merge commit was tested, empty when the
	// tested head is not a story merge.
	StoryKey string
	Seed     int64
	// Reran is true when the suite ran a second time on the same commit to
	// confirm its candidate regressions.
	Reran  bool
	State  string
	Reason string
	// BaselineRunID is the earlier clean run the tests were compared with, 0
	// when there was none.
	BaselineRunID int64
	ReportedAt    time.Time
	StartedAt     time.Time
	FinishedAt    time.Time
}

// ImplementSuiteTest is the result of one test in a suite run.
type ImplementSuiteTest struct {
	TestID string
	Status string
	// RerunStatus is the state on the confirming rerun, empty without one.
	RerunStatus string
	Regression  bool
	Note        string
}

// Green reports whether the test counts as passed in its run: it passed, or
// it failed first and passed on the confirming rerun.
func (t ImplementSuiteTest) Green() bool {
	return t.Status == ImplementTestPassed || t.RerunStatus == ImplementTestPassed
}

func validImplementTestStatus(s string) bool {
	return slices.Contains([]string{ImplementTestPassed, ImplementTestFailed, ImplementTestError, ImplementTestSkipped, ImplementTestMissing}, s)
}

const implementSuiteRunColumns = `id,parent,generation,commit_sha,story_key,seed,reran,state,reason,COALESCE(baseline_run_id,0),reported_at,started_at,finished_at`

// RecordImplementSuiteRun stores one finished suite run with every test result
// in one transaction and returns it with its id.
func (db *DB) RecordImplementSuiteRun(ctx context.Context, run ImplementSuiteRun, tests []ImplementSuiteTest) (ImplementSuiteRun, error) {
	if run.Parent == "" || run.Generation < 1 || len(run.Commit) != 40 && len(run.Commit) != 64 ||
		run.State != ImplementSuiteClean && run.State != ImplementSuiteRegression || run.StartedAt.IsZero() || run.FinishedAt.IsZero() ||
		len(run.Reason) > maxImplementSuiteText || len(tests) > MaxImplementSuiteTests || run.BaselineRunID < 0 {
		return ImplementSuiteRun{}, errors.New("store: invalid implement suite run")
	}
	seen := make(map[string]bool, len(tests))
	for _, t := range tests {
		if t.TestID == "" || len(t.TestID) > MaxImplementSuiteTestID || seen[t.TestID] || !validImplementTestStatus(t.Status) ||
			t.RerunStatus != "" && !validImplementTestStatus(t.RerunStatus) || len(t.Note) > maxImplementSuiteText {
			return ImplementSuiteRun{}, fmt.Errorf("store: invalid implement suite test %q", t.TestID)
		}
		seen[t.TestID] = true
	}
	var baseline any
	if run.BaselineRunID > 0 {
		baseline = run.BaselineRunID
	}
	err := db.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO implement_suite_runs(parent,generation,commit_sha,story_key,seed,reran,state,reason,baseline_run_id,started_at,finished_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			run.Parent, run.Generation, run.Commit, run.StoryKey, run.Seed, run.Reran, run.State, run.Reason, baseline, FormatTime(run.StartedAt), FormatTime(run.FinishedAt))
		if err != nil {
			return err
		}
		if run.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO implement_suite_tests(run_id,parent,test_id,status,rerun_status,regression,note) VALUES(?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, t := range tests {
			if _, err := stmt.ExecContext(ctx, run.ID, run.Parent, t.TestID, t.Status, t.RerunStatus, t.Regression, t.Note); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ImplementSuiteRun{}, fmt.Errorf("store: record implement suite run: %w", err)
	}
	run.ReportedAt = time.Time{}
	return run, nil
}

// GetImplementSuiteRun returns one run, or ErrNotFound.
func (db *DB) GetImplementSuiteRun(ctx context.Context, id int64) (ImplementSuiteRun, error) {
	return scanImplementSuiteRun(db.sql.QueryRowContext(ctx, `SELECT `+implementSuiteRunColumns+` FROM implement_suite_runs WHERE id=?`, id))
}

// LatestImplementSuiteRun returns the newest run of a parent's generation, or ErrNotFound.
func (db *DB) LatestImplementSuiteRun(ctx context.Context, parent string, generation int64) (ImplementSuiteRun, error) {
	return scanImplementSuiteRun(db.sql.QueryRowContext(ctx, `SELECT `+implementSuiteRunColumns+` FROM implement_suite_runs WHERE parent=? AND generation=? ORDER BY id DESC LIMIT 1`, parent, generation))
}

// LatestCleanImplementSuiteRun returns the newest clean run of a parent's
// generation, or ErrNotFound.
func (db *DB) LatestCleanImplementSuiteRun(ctx context.Context, parent string, generation int64) (ImplementSuiteRun, error) {
	return scanImplementSuiteRun(db.sql.QueryRowContext(ctx, `SELECT `+implementSuiteRunColumns+` FROM implement_suite_runs WHERE parent=? AND generation=? AND state='clean' ORDER BY id DESC LIMIT 1`, parent, generation))
}

// ImplementSuiteRunOnCommit reports whether any run of a parent's generation
// tested commit.
func (db *DB) ImplementSuiteRunOnCommit(ctx context.Context, parent string, generation int64, commit string) (bool, error) {
	var n int
	if err := db.sql.QueryRowContext(ctx, `SELECT count(*) FROM implement_suite_runs WHERE parent=? AND generation=? AND commit_sha=?`, parent, generation, commit).Scan(&n); err != nil {
		return false, fmt.Errorf("store: find implement suite run: %w", err)
	}
	return n > 0, nil
}

// ImplementSuiteTests returns the test results of a run, ordered by test id.
func (db *DB) ImplementSuiteTests(ctx context.Context, runID int64) ([]ImplementSuiteTest, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT test_id,status,rerun_status,regression,note FROM implement_suite_tests WHERE run_id=? ORDER BY test_id`, runID)
	if err != nil {
		return nil, fmt.Errorf("store: list implement suite tests: %w", err)
	}
	defer rows.Close()
	var out []ImplementSuiteTest
	for rows.Next() {
		var t ImplementSuiteTest
		if err := rows.Scan(&t.TestID, &t.Status, &t.RerunStatus, &t.Regression, &t.Note); err != nil {
			return nil, fmt.Errorf("store: read implement suite test: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list implement suite tests: %w", err)
	}
	return out, nil
}

// MarkImplementSuiteReported records that the regression report of a run was
// posted. Marking it again keeps the first time.
func (db *DB) MarkImplementSuiteReported(ctx context.Context, id int64, at time.Time) error {
	if id < 1 || at.IsZero() {
		return errors.New("store: invalid implement suite report")
	}
	res, err := db.sql.ExecContext(ctx, `UPDATE implement_suite_runs SET reported_at=? WHERE id=? AND reported_at=''`, FormatTime(at), id)
	if err != nil {
		return fmt.Errorf("store: mark implement suite reported: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		if _, err := db.GetImplementSuiteRun(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func scanImplementSuiteRun(row scanner) (ImplementSuiteRun, error) {
	var out ImplementSuiteRun
	var reported, started, finished string
	if err := row.Scan(&out.ID, &out.Parent, &out.Generation, &out.Commit, &out.StoryKey, &out.Seed, &out.Reran, &out.State, &out.Reason, &out.BaselineRunID, &reported, &started, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ImplementSuiteRun{}, ErrNotFound
		}
		return ImplementSuiteRun{}, fmt.Errorf("store: read implement suite run: %w", err)
	}
	var err error
	if reported != "" {
		if out.ReportedAt, err = ParseTime(reported); err != nil {
			return ImplementSuiteRun{}, err
		}
	}
	if out.StartedAt, err = ParseTime(started); err != nil {
		return ImplementSuiteRun{}, err
	}
	if out.FinishedAt, err = ParseTime(finished); err != nil {
		return ImplementSuiteRun{}, err
	}
	return out, nil
}
