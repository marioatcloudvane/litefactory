package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
)

// PGServer is an admin connection to the Postgres server that holds the
// test-environment service's template databases and their copies. It
// implements testenv.Server.
type PGServer struct {
	base *url.URL
	sql  *sql.DB
}

// Bounds for CREATE DATABASE … TEMPLATE while the template still has sessions.
const (
	pgCreateAttempts = 20
	pgCreateBackoff  = 100 * time.Millisecond
)

// pgObjectInUse is SQLSTATE 55006: source database is being accessed by other users.
const pgObjectInUse = "55006"

// OpenPGServer connects to the server at adminURL (postgres:// or
// postgresql://) with a role that may create and drop databases. Errors never
// carry the URL's password.
func OpenPGServer(ctx context.Context, adminURL string) (*PGServer, error) {
	u, err := parsePGURL(adminURL)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		return nil, fmt.Errorf("open test postgres server %s: %w", u.Redacted(), err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect test postgres server %s: %w", u.Redacted(), err)
	}
	return &PGServer{base: u, sql: db}, nil
}

func parsePGURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// url errors quote the input, password included.
		return nil, errors.New("test postgres server URL does not parse")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, fmt.Errorf("test postgres server URL %s: scheme must be postgres or postgresql", u.Redacted())
	}
	if u.Host == "" {
		return nil, fmt.Errorf("test postgres server URL %s has no host", u.Redacted())
	}
	return u, nil
}

// Close closes the admin connection pool.
func (s *PGServer) Close() error { return s.sql.Close() }

// DSN returns the admin URL with its database replaced by name.
func (s *PGServer) DSN(name string) string {
	u := *s.base
	u.Path, u.RawPath = "/"+name, ""
	return u.String()
}

func quotePGIdent(name string) string { return pgx.Identifier{name}.Sanitize() }

// CreateDatabase creates name, as a copy of template when it is not empty and
// of template0 otherwise. While the template still has sessions it ends them
// and retries for about two seconds.
func (s *PGServer) CreateDatabase(ctx context.Context, name, template string) error {
	tpl := "template0"
	if template != "" {
		tpl = template
	}
	//nolint:gosec // G202: DDL takes no parameters; both identifiers are quoted by pgx.Identifier.Sanitize.
	stmt := "CREATE DATABASE " + quotePGIdent(name) + " TEMPLATE " + quotePGIdent(tpl)
	var err error
	for attempt := 1; ; attempt++ {
		if _, err = s.sql.ExecContext(ctx, stmt); err == nil {
			return nil
		}
		var pgErr *pgconn.PgError
		if template == "" || attempt >= pgCreateAttempts || !errors.As(err, &pgErr) || pgErr.Code != pgObjectInUse {
			break
		}
		if terr := s.TerminateConnections(ctx, template); terr != nil {
			return terr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pgCreateBackoff):
		}
	}
	return fmt.Errorf("create database %s from %s: %w", name, tpl, err)
}

// MarkTemplate flags name as a template database.
func (s *PGServer) MarkTemplate(ctx context.Context, name string) error {
	if _, err := s.sql.ExecContext(ctx, "ALTER DATABASE "+quotePGIdent(name)+" IS_TEMPLATE true"); err != nil {
		return fmt.Errorf("mark %s as template: %w", name, err)
	}
	return nil
}

// TerminateConnections ends every other session connected to name.
func (s *PGServer) TerminateConnections(ctx context.Context, name string) error {
	if _, err := s.sql.ExecContext(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=$1 AND pid<>pg_backend_pid()`, name); err != nil {
		return fmt.Errorf("end sessions on %s: %w", name, err)
	}
	return nil
}

// DropDatabase drops name if it exists, clearing its template flag and
// ending its sessions.
func (s *PGServer) DropDatabase(ctx context.Context, name string) error {
	var exists bool
	if err := s.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname=$1)`, name).Scan(&exists); err != nil {
		return fmt.Errorf("look up database %s: %w", name, err)
	}
	if !exists {
		return nil
	}
	if _, err := s.sql.ExecContext(ctx, "ALTER DATABASE "+quotePGIdent(name)+" IS_TEMPLATE false"); err != nil {
		return fmt.Errorf("clear template flag on %s: %w", name, err)
	}
	if _, err := s.sql.ExecContext(ctx, "DROP DATABASE IF EXISTS "+quotePGIdent(name)+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop database %s: %w", name, err)
	}
	return nil
}

// ListDatabases returns the sorted names of the databases starting with prefix.
func (s *PGServer) ListDatabases(ctx context.Context, prefix string) ([]string, error) {
	rows, err := s.sql.QueryContext(ctx, `SELECT datname FROM pg_database WHERE left(datname, length($1))=$1 ORDER BY datname`, prefix)
	if err != nil {
		return nil, fmt.Errorf("list databases %s*: %w", prefix, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// DatabaseSize returns the on-disk size of name in bytes.
func (s *PGServer) DatabaseSize(ctx context.Context, name string) (int64, error) {
	var size int64
	if err := s.sql.QueryRowContext(ctx, `SELECT pg_database_size($1)`, name).Scan(&size); err != nil {
		return 0, fmt.Errorf("size of database %s: %w", name, err)
	}
	return size, nil
}
