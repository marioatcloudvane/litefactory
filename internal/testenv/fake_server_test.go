package testenv

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeServer is an in-process stand-in for a Postgres server: every database
// is one directory under root, and its DSN is that directory's path. Seeds,
// health checks and the fixture app recognise a DSN that is not a postgres://
// URL as such a directory.
type fakeServer struct {
	root string

	mu           sync.Mutex
	sessions     map[string]int
	templates    map[string]bool
	emptyCreates map[string]int
}

var _ Server = (*fakeServer)(nil)

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	root := filepath.Join(t.TempDir(), "pg")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("create fake server root: %v", err)
	}
	return &fakeServer{
		root:         root,
		sessions:     map[string]int{},
		templates:    map[string]bool{},
		emptyCreates: map[string]int{},
	}
}

func (f *fakeServer) DSN(name string) string { return filepath.Join(f.root, name) }

func (f *fakeServer) exists(name string) bool {
	st, err := os.Stat(f.DSN(name))
	return err == nil && st.IsDir()
}

func (f *fakeServer) CreateDatabase(ctx context.Context, name, template string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("fake server: invalid database name %q", name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exists(name) {
		return fmt.Errorf("fake server: database %q already exists", name)
	}
	if template == "" {
		f.emptyCreates[name]++
		return os.Mkdir(f.DSN(name), 0o755)
	}
	if !f.exists(template) {
		return fmt.Errorf("fake server: template database %q does not exist", template)
	}
	if n := f.sessions[template]; n > 0 {
		return fmt.Errorf("fake server: source database %q is being accessed by other users (%d sessions)", template, n)
	}
	return copyTree(f.DSN(template), f.DSN(name))
}

func (f *fakeServer) MarkTemplate(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.exists(name) {
		return fmt.Errorf("fake server: mark template: database %q does not exist", name)
	}
	f.templates[name] = true
	return ctx.Err()
}

func (f *fakeServer) TerminateConnections(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[name] = 0
	return ctx.Err()
}

func (f *fakeServer) DropDatabase(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("fake server: invalid database name %q", name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, name)
	delete(f.templates, name)
	return os.RemoveAll(f.DSN(name))
}

func (f *fakeServer) ListDatabases(ctx context.Context, prefix string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, ctx.Err()
}

func (f *fakeServer) DatabaseSize(ctx context.Context, name string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.exists(name) {
		return 0, fmt.Errorf("fake server: database %q does not exist", name)
	}
	var total int64
	err := filepath.WalkDir(f.DSN(name), func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, ctx.Err()
}

// openSession simulates a client connected to name, which blocks
// CreateDatabase from using name as a template until the session ends.
func (f *fakeServer) openSession(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[name]++
}

func (f *fakeServer) sessionCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[name]
}

func (f *fakeServer) isTemplate(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.templates[name]
}

// builds reports how many times name was created from no template, that is
// how many times a template of that name was built.
func (f *fakeServer) builds(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.emptyCreates[name]
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, info.Mode().Perm())
		default:
			return errors.New("fake server: unsupported file type at " + path)
		}
	})
}

func TestFakeServerRefusesTemplateWithOpenSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeServer(t)
	if err := f.CreateDatabase(ctx, "lft_x", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.DSN("lft_x"), "data"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.openSession("lft_x")
	if err := f.CreateDatabase(ctx, "lfc_a", "lft_x"); err == nil {
		t.Fatal("CreateDatabase from a template with an open session succeeded; want refusal")
	}
	if err := f.TerminateConnections(ctx, "lft_x"); err != nil {
		t.Fatal(err)
	}
	if err := f.CreateDatabase(ctx, "lfc_a", "lft_x"); err != nil {
		t.Fatalf("CreateDatabase after TerminateConnections: %v", err)
	}
	if n, err := f.DatabaseSize(ctx, "lfc_a"); err != nil || n != 3 {
		t.Fatalf("DatabaseSize(lfc_a) = %d, %v; want 3, nil", n, err)
	}
	names, err := f.ListDatabases(ctx, "lf")
	if err != nil || strings.Join(names, ",") != "lfc_a,lft_x" {
		t.Fatalf("ListDatabases = %v, %v; want [lfc_a lft_x]", names, err)
	}
	if f.builds("lft_x") != 1 || f.builds("lfc_a") != 0 {
		t.Fatalf("builds lft_x=%d lfc_a=%d; want 1 and 0", f.builds("lft_x"), f.builds("lfc_a"))
	}
}
