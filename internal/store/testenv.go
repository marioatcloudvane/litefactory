package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TestEnvTemplate records one Postgres template database built by the
// test-environment service (internal/testenv) for a repository's named state.
type TestEnvTemplate struct {
	Name      string // database name, unique
	Repo      string
	State     string
	Hash      string
	Status    string // "ready" or "repair"
	CreatedAt time.Time
}

// TestEnvCopy records one copy of a template handed out or kept warm by the
// test-environment service.
type TestEnvCopy struct {
	ID        string // also the copy's database name, unique
	Repo      string
	State     string
	Template  string // template database name
	Status    string // "pooled" or "leased"
	PerTest   bool   // dropped on release instead of returning to the pool
	CreatedAt time.Time
	LeasedAt  time.Time // zero while pooled
}

const (
	testEnvTemplateColumns = `name,repo,state,hash,status,created_at`
	testEnvCopyColumns     = `id,repo,state,template,status,per_test,created_at,leased_at`
)

// PutTestEnvTemplate inserts t, or replaces the row with the same name.
func (db *DB) PutTestEnvTemplate(ctx context.Context, t TestEnvTemplate) error {
	if t.Name == "" {
		return errors.New("store: test environment template requires a name")
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO testenv_templates(`+testEnvTemplateColumns+`) VALUES(?,?,?,?,?,?)
ON CONFLICT(name) DO UPDATE SET repo=excluded.repo, state=excluded.state, hash=excluded.hash, status=excluded.status, created_at=excluded.created_at`,
		t.Name, t.Repo, t.State, t.Hash, t.Status, FormatTime(t.CreatedAt))
	if err != nil {
		return fmt.Errorf("put test environment template %s: %w", t.Name, err)
	}
	return nil
}

// TestEnvTemplates returns the templates of repo ordered by name; an empty
// repo returns every repository's templates.
func (db *DB) TestEnvTemplates(ctx context.Context, repo string) ([]TestEnvTemplate, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+testEnvTemplateColumns+` FROM testenv_templates WHERE ?='' OR repo=? ORDER BY name`, repo, repo)
	if err != nil {
		return nil, fmt.Errorf("list test environment templates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TestEnvTemplate
	for rows.Next() {
		var t TestEnvTemplate
		var created string
		if err := rows.Scan(&t.Name, &t.Repo, &t.State, &t.Hash, &t.Status, &created); err != nil {
			return nil, err
		}
		if t.CreatedAt, err = ParseTime(created); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTestEnvTemplate removes the template row name; a missing row is not an error.
func (db *DB) DeleteTestEnvTemplate(ctx context.Context, name string) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM testenv_templates WHERE name=?`, name); err != nil {
		return fmt.Errorf("delete test environment template %s: %w", name, err)
	}
	return nil
}

// PutTestEnvCopy inserts c, or replaces the row with the same id. A zero
// LeasedAt is stored as NULL.
func (db *DB) PutTestEnvCopy(ctx context.Context, c TestEnvCopy) error {
	if c.ID == "" {
		return errors.New("store: test environment copy requires an id")
	}
	var leased sql.NullString
	if !c.LeasedAt.IsZero() {
		leased = sql.NullString{String: FormatTime(c.LeasedAt), Valid: true}
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO testenv_copies(`+testEnvCopyColumns+`) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET repo=excluded.repo, state=excluded.state, template=excluded.template, status=excluded.status,
 per_test=excluded.per_test, created_at=excluded.created_at, leased_at=excluded.leased_at`,
		c.ID, c.Repo, c.State, c.Template, c.Status, c.PerTest, FormatTime(c.CreatedAt), leased)
	if err != nil {
		return fmt.Errorf("put test environment copy %s: %w", c.ID, err)
	}
	return nil
}

// TestEnvCopies returns the copies of repo ordered by id; an empty repo
// returns every repository's copies.
func (db *DB) TestEnvCopies(ctx context.Context, repo string) ([]TestEnvCopy, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+testEnvCopyColumns+` FROM testenv_copies WHERE ?='' OR repo=? ORDER BY id`, repo, repo)
	if err != nil {
		return nil, fmt.Errorf("list test environment copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TestEnvCopy
	for rows.Next() {
		var c TestEnvCopy
		var created string
		var leased sql.NullString
		if err := rows.Scan(&c.ID, &c.Repo, &c.State, &c.Template, &c.Status, &c.PerTest, &created, &leased); err != nil {
			return nil, err
		}
		if c.CreatedAt, err = ParseTime(created); err != nil {
			return nil, err
		}
		if leased.Valid {
			if c.LeasedAt, err = ParseTime(leased.String); err != nil {
				return nil, err
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteTestEnvCopy removes the copy row id; a missing row is not an error.
func (db *DB) DeleteTestEnvCopy(ctx context.Context, id string) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM testenv_copies WHERE id=?`, id); err != nil {
		return fmt.Errorf("delete test environment copy %s: %w", id, err)
	}
	return nil
}
