package testenv

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/cloudvane/litefactory/internal/store"
)

// The fixture repository's seeds, health checks and app run this test binary
// as a helper process: the state file's commands set LF_TESTENV_HELPER and
// call "$LF_TESTENV_FIXTURE_BIN", which TestMain points at the test binary.
const (
	helperEnv     = "LF_TESTENV_HELPER"
	fixtureBinEnv = "LF_TESTENV_FIXTURE_BIN"
	postgresEnv   = "LF_TESTENV_POSTGRES_URL"

	// seedLogName is appended to by every seed run, in the repository
	// directory the seed runs in, so a test can count template builds.
	seedLogName = ".lf-seed.log"

	fixtureOwnerToken = "tok-owner-secret-123"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode == "cli" {
		os.Exit(runCLIShim(os.Args[1:]))
	} else if mode != "" {
		os.Exit(runFixtureHelper(mode, os.Args[1:]))
	}
	bin, err := os.Executable()
	if err != nil {
		bin, err = filepath.Abs(os.Args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testenv tests: cannot locate the test binary:", err)
		os.Exit(2)
	}
	if err := os.Setenv(fixtureBinEnv, bin); err != nil {
		fmt.Fprintln(os.Stderr, "testenv tests:", err)
		os.Exit(2)
	}
	os.Exit(m.Run())
}

// runFixtureHelper is the fixture repository's seed, health check or app.
func runFixtureHelper(mode string, args []string) int {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "fixture helper: TEST_DATABASE_URL is unset")
		return 2
	}
	var err error
	switch mode {
	case "seed":
		if len(args) != 1 {
			err = errors.New("usage: seed <state>")
			break
		}
		err = helperSeed(dsn, args[0])
	case "health":
		if len(args) != 1 {
			err = errors.New("usage: health <check>")
			break
		}
		err = helperHealth(dsn, args[0])
	case "app":
		err = helperApp(dsn)
	default:
		err = fmt.Errorf("unknown helper mode %q", mode)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fixture helper %s %v: %v\n", mode, args, err)
		return 1
	}
	return 0
}

func isPostgresDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}

// seedPadding gives every fake database a measurable size.
var seedPadding = strings.Repeat("x", 4096)

func helperSeed(dsn, state string) error {
	if state != "fresh" && state != "initialized" {
		return fmt.Errorf("unknown state %q", state)
	}
	if isPostgresDSN(dsn) {
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return err
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		stmts := []string{
			`CREATE TABLE schema_version (version text NOT NULL)`,
			`INSERT INTO schema_version (version) VALUES ('001')`,
			`CREATE TABLE users (name text PRIMARY KEY)`,
			`CREATE TABLE notes (body text NOT NULL)`,
		}
		if state == "initialized" {
			stmts = append(stmts, `INSERT INTO users (name) VALUES ('admin')`)
		}
		for _, s := range stmts {
			if _, err := db.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("%s: %w", s, err)
			}
		}
	} else {
		files := map[string]string{"migrations_head": "001", "padding": seedPadding}
		if state == "initialized" {
			files["user_admin"] = "admin"
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dsn, name), []byte(content), 0o644); err != nil {
				return err
			}
		}
	}
	logf, err := os.OpenFile(seedLogName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(logf, "%s %s %s\n", state, os.Getenv("LF_TESTENV_HASH"), databaseName(dsn))
	return errors.Join(err, logf.Close())
}

func helperHealth(dsn, check string) error {
	if isPostgresDSN(dsn) {
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return err
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var n int
		switch check {
		case "migrations-at-head":
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM schema_version WHERE version = '001'`).Scan(&n)
		case "admin-present":
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE name = 'admin'`).Scan(&n)
		default:
			return fmt.Errorf("unknown check %q", check)
		}
		if err != nil {
			return fmt.Errorf("check %s: %w", check, err)
		}
		if n != 1 {
			return fmt.Errorf("check %s failed: found %d matching rows, want 1", check, n)
		}
		return nil
	}
	var file, want string
	switch check {
	case "migrations-at-head":
		file, want = "migrations_head", "001"
	case "admin-present":
		file, want = "user_admin", "admin"
	default:
		return fmt.Errorf("unknown check %q", check)
	}
	got, err := os.ReadFile(filepath.Join(dsn, file))
	if err != nil {
		return fmt.Errorf("check %s failed: %w", check, err)
	}
	if string(got) != want {
		return fmt.Errorf("check %s failed: %s is %q, want %q", check, file, got, want)
	}
	return nil
}

// helperApp serves GET /healthz and the authenticated GET /me on
// 127.0.0.1:$PORT until it is killed or its parent goes away.
func helperApp(dsn string) error {
	port := os.Getenv("PORT")
	if port == "" {
		return errors.New("PORT is unset")
	}
	token := os.Getenv("LF_TESTENV_TOKEN_OWNER")
	if token == "" {
		return errors.New("LF_TESTENV_TOKEN_OWNER is unset")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"database": databaseName(dsn)})
	})
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return err
	}
	parent := os.Getppid()
	go func() {
		deadline := time.Now().Add(10 * time.Minute)
		for time.Now().Before(deadline) && os.Getppid() == parent {
			time.Sleep(200 * time.Millisecond)
		}
		os.Exit(0)
	}()
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// databaseName returns the database a DSN points at: the last path element
// of a postgres:// URL or of a fake server directory.
func databaseName(dsn string) string {
	if isPostgresDSN(dsn) {
		u, err := url.Parse(dsn)
		if err != nil {
			return ""
		}
		return path.Base(u.Path)
	}
	return filepath.Base(dsn)
}

// copyFixture copies testdata/<name> into a fresh temporary directory, so a
// test may change the copy.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "repo")
	if err := copyTree(filepath.Join("testdata", name), dst); err != nil {
		t.Fatalf("copy fixture %s: %v", name, err)
	}
	return dst
}

// editFile replaces old with repl in the file rel under dir; old must occur.
func editFile(t *testing.T, dir, rel, old, repl string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not contain %q", rel, old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), old, repl, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendFile(t *testing.T, dir, rel, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, rel), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// seedRuns returns how many times the seed of state ran in repoDir.
func seedRuns(t *testing.T, repoDir, state string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoDir, seedLogName))
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == state {
			n++
		}
	}
	return n
}

// recordingServer wraps a Server, counts template builds (creates from no
// template) per name and remembers every database it created so cleanup can
// drop them from a real server.
type recordingServer struct {
	Server

	mu           sync.Mutex
	created      map[string]bool
	emptyCreates map[string]int
}

func (r *recordingServer) CreateDatabase(ctx context.Context, name, template string) error {
	r.mu.Lock()
	r.created[name] = true
	if template == "" {
		r.emptyCreates[name]++
	}
	r.mu.Unlock()
	return r.Server.CreateDatabase(ctx, name, template)
}

func (r *recordingServer) builds(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.emptyCreates[name]
}

func (r *recordingServer) createdNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.created))
	for n := range r.created {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// env is one test's environment: a server backend, a registry, a fixture
// repository copy and a unique repository identity.
type env struct {
	backend string
	server  *recordingServer
	fake    *fakeServer // nil on the postgres backend
	pgAdmin string      // admin URL on the postgres backend
	reg     *store.DB
	repo    string
	repoDir string
}

// forEachBackend runs fn as the subtests "fake" and "postgres". The postgres
// subtest runs only against the dedicated server named by
// LF_TESTENV_POSTGRES_URL. parallel marks the subtests parallel.
func forEachBackend(t *testing.T, parallel bool, fn func(t *testing.T, e *env)) {
	t.Helper()
	for _, backend := range []string{"fake", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			if parallel {
				t.Parallel()
			}
			fn(t, newEnv(t, backend))
		})
	}
}

func newEnv(t *testing.T, backend string) *env {
	t.Helper()
	ctx := context.Background()
	e := &env{backend: backend}
	switch backend {
	case "fake":
		e.fake = newFakeServer(t)
		e.server = &recordingServer{Server: e.fake, created: map[string]bool{}, emptyCreates: map[string]int{}}
	case "postgres":
		admin := os.Getenv(postgresEnv)
		if admin == "" {
			t.Skipf("%s is unset; set it to the admin URL of a dedicated test Postgres server to run the postgres backend", postgresEnv)
		}
		pg, err := store.OpenPGServer(ctx, admin)
		if err != nil {
			t.Fatalf("open Postgres server from %s: %v", postgresEnv, err)
		}
		e.pgAdmin = admin
		e.server = &recordingServer{Server: pg, created: map[string]bool{}, emptyCreates: map[string]int{}}
		t.Cleanup(func() {
			cctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			for _, name := range e.server.createdNames() {
				if err := pg.DropDatabase(cctx, name); err != nil {
					t.Errorf("cleanup: drop %s: %v", name, err)
				}
			}
			pg.Close()
		})
	default:
		t.Fatalf("unknown backend %q", backend)
	}
	reg, err := store.Open(ctx, filepath.Join(t.TempDir(), "lf.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	if err := reg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e.reg = reg
	e.repo = "test:" + sanitize(t.Name()) + "-" + randomHex(t, 4)
	e.repoDir = copyFixture(t, "repo-states")
	return e
}

var nonName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func sanitize(s string) string { return nonName.ReplaceAllString(s, "_") }

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// service returns a Service over e with sensible test defaults; mod may
// adjust the options.
func (e *env) service(mod func(*Options)) *Service {
	opts := Options{
		Repo:           e.repo,
		RepoDir:        e.repoDir,
		CommandTimeout: 2 * time.Minute,
	}
	if mod != nil {
		mod(&opts)
	}
	return New(e.server, e.reg, opts)
}

// request asks for a copy and registers a cleanup that releases it as dirty.
func (e *env) request(t *testing.T, s *Service, state string, ro RequestOptions) *Descriptor {
	t.Helper()
	d, err := s.Request(context.Background(), state, ro)
	if err != nil {
		t.Fatalf("Request(%s): %v", state, err)
	}
	if d == nil {
		t.Fatalf("Request(%s) returned a nil descriptor", state)
	}
	t.Cleanup(func() { _ = s.Release(context.Background(), d.ID, true) })
	return d
}

// databases lists the databases with prefix that this test created on the
// server (directly or through the service), so tests sharing one real
// server do not see each other's databases.
func (e *env) databases(t *testing.T, prefix string) []string {
	t.Helper()
	names, err := e.server.ListDatabases(context.Background(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	e.server.mu.Lock()
	defer e.server.mu.Unlock()
	var own []string
	for _, n := range names {
		if e.server.created[n] {
			own = append(own, n)
		}
	}
	return own
}

func (e *env) hasDatabase(t *testing.T, name string) bool {
	t.Helper()
	for _, n := range e.databases(t, name) {
		if n == name {
			return true
		}
	}
	return false
}

func (e *env) size(t *testing.T, name string) int64 {
	t.Helper()
	n, err := e.server.DatabaseSize(context.Background(), name)
	if err != nil {
		t.Fatalf("DatabaseSize(%s): %v", name, err)
	}
	return n
}

func (e *env) openSQL(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// writeRow writes one row into the database at dsn.
func (e *env) writeRow(t *testing.T, dsn, body string) {
	t.Helper()
	if e.fake != nil {
		if err := os.WriteFile(filepath.Join(dsn, "note_"+body), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	db := e.openSQL(t, dsn)
	if _, err := db.ExecContext(context.Background(), `INSERT INTO notes (body) VALUES ($1)`, body); err != nil {
		t.Fatalf("write row into %s: %v", databaseName(dsn), err)
	}
	_ = db.Close()
}

// rows returns the rows written by writeRow into the database at dsn.
func (e *env) rows(t *testing.T, dsn string) []string {
	t.Helper()
	var out []string
	if e.fake != nil {
		entries, err := os.ReadDir(dsn)
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range entries {
			if b, ok := strings.CutPrefix(en.Name(), "note_"); ok {
				out = append(out, b)
			}
		}
		return out
	}
	db := e.openSQL(t, dsn)
	defer db.Close()
	rs, err := db.QueryContext(context.Background(), `SELECT body FROM notes ORDER BY body`)
	if err != nil {
		t.Fatalf("read rows of %s: %v", databaseName(dsn), err)
	}
	defer rs.Close()
	for rs.Next() {
		var b string
		if err := rs.Scan(&b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// holdSession opens a client session on database name and keeps it open
// until the returned function is called or the test ends.
func (e *env) holdSession(t *testing.T, name string) func() {
	t.Helper()
	if e.fake != nil {
		e.fake.openSession(name)
		return func() { _ = e.fake.TerminateConnections(context.Background(), name) }
	}
	db := e.openSQL(t, e.server.DSN(name))
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("open session on %s: %v", name, err)
	}
	if err := conn.PingContext(context.Background()); err != nil {
		t.Fatalf("ping session on %s: %v", name, err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { _ = conn.Close(); _ = db.Close() }) }
	t.Cleanup(stop)
	return stop
}

func (e *env) copies(t *testing.T) []store.TestEnvCopy {
	t.Helper()
	cs, err := e.reg.TestEnvCopies(context.Background(), e.repo)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func (e *env) templates(t *testing.T) []store.TestEnvTemplate {
	t.Helper()
	ts, err := e.reg.TestEnvTemplates(context.Background(), e.repo)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// httpGet performs a GET with an optional bearer token and a short timeout
// and returns the status code and body.
func httpGet(t *testing.T, rawURL, token string) (int, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}
