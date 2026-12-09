package turn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
)

// testScopeGit is a real repository with a feature branch on a bare origin and
// one worktree on a branch cut from it.
type testScopeGit struct {
	repo     *gittest.Repo
	worktree *git.Worktree
}

func newTestScopeGit(t *testing.T, branch string, create bool) *testScopeGit {
	t.Helper()
	repo := gittest.New(t)
	repo.WriteFile("app/orders.py", "def orders(): return []\n")
	repo.WriteFile("tests/test_orders.py", "def test_tp_010_orders(): pass\n")
	repo.WriteFile("seeds/fresh.sql", "select 1;\n")
	repo.WriteFile(".litefactory/test-states.yaml", "version: 1\nadopted: true\nstates:\n  fresh:\n    seed: \"true\"\n    inputs: [seeds/fresh.sql]\n")
	repo.Commit("product, tests and an adopted state file")
	repo.Git("branch", implementFeature)
	repo.Git("push", "--quiet", "origin", implementFeature)
	repo.Git("fetch", "--quiet", "origin")
	binary, err := git.Resolve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	clone, err := binary.Open(t.Context(), repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	opts := git.WorktreeAddOptions{Branch: branch}
	if create {
		opts.CreateFrom = "origin/" + implementFeature
	}
	worktree, err := clone.WorktreeAdd(t.Context(), filepath.Join(t.TempDir(), "wt"), opts)
	if err != nil {
		t.Fatal(err)
	}
	return &testScopeGit{repo: repo, worktree: worktree}
}

func (g *testScopeGit) write(t *testing.T, rel, content string) {
	t.Helper()
	full := filepath.Join(g.worktree.Path(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestTP013WorkerAndEngineerScopesAreRefused proves the two write boundaries of
// test-first Implement on real git: a story worker's change to a test or state
// file is refused and becomes the attempt's failure naming the files, and the
// test engineer's change to product code is refused, names the files and is
// not saved, while its test-only change is saved.
func TestTP013WorkerAndEngineerScopesAreRefused(t *testing.T) {
	t.Run("worker before adoption", func(t *testing.T) {
		f := newImplementWorkerFixture(t)
		g := newTestScopeGit(t, "lf/1-story-001", true)
		if err := os.Remove(filepath.Join(g.worktree.Path(), ".litefactory", "test-states.yaml")); err != nil {
			t.Fatal(err)
		}
		f.rt.definition = mustCaptureImplement(t)
		f.rt.worktree = func() (*git.Worktree, error) { return g.worktree, nil }
		g.write(t, "tests/test_orders.py", "def test_orders(): assert True\n")
		res, err := f.rt.scope(t.Context(), f.rt.opts, ActivityRequest{})
		if err != nil || res.Outcome != "kept" {
			t.Fatalf("a repository without adopted states keeps its old rules: %+v %v", res, err)
		}
	})

	t.Run("worker", func(t *testing.T) {
		f := newImplementWorkerFixture(t)
		ctx := t.Context()
		g := newTestScopeGit(t, "lf/1-story-001", true)
		repo, err := f.db.UpsertRepo(ctx, store.Repo{Path: t.TempDir(), Forge: store.ForgeGitHub, Owner: implementParent.Owner, Name: implementParent.Repo, RemoteURL: "git@github.com:acme/api.git", BaseBranch: "main", FeaturePrefix: "lf", WorktreeRoot: filepath.Join(t.TempDir(), "w")})
		if err != nil {
			t.Fatal(err)
		}
		parent, err := f.db.GetOrCreateSession(ctx, repo, implementParent.Issue)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.db.FreezeSessionSlug(ctx, parent.ID, "feature", implementFeature); err != nil {
			t.Fatal(err)
		}
		f.rt.definition = mustCaptureImplement(t)
		f.rt.worktree = func() (*git.Worktree, error) { return g.worktree, nil }

		g.write(t, "app/orders.py", "def orders(): return [1]\n")
		res, err := f.rt.scope(ctx, f.rt.opts, ActivityRequest{})
		if err != nil || res.Outcome != "kept" {
			t.Fatalf("a product-only change is kept: %+v %v", res, err)
		}

		g.write(t, "tests/test_orders.py", "def test_tp_010_orders(): assert True\n")
		g.write(t, ".litefactory/test-states.yaml", "version: 1\nadopted: true\nstates:\n  fresh:\n    seed: \"false\"\n    inputs: [seeds/fresh.sql]\n")
		res, err = f.rt.scope(ctx, f.rt.opts, ActivityRequest{})
		if err != nil || res.Outcome != "refused" {
			t.Fatalf("a change to a test and a state file is refused: %+v %v", res, err)
		}
		row := f.row("story-001")
		for _, want := range []string{"`tests/test_orders.py`", "`.litefactory/test-states.yaml`"} {
			if !strings.Contains(row.LastFailure, want) {
				t.Fatalf("the attempt's failure names %s: %q", want, row.LastFailure)
			}
		}
		if strings.Contains(row.LastFailure, "app/orders.py") || row.Attempts != 1 {
			t.Fatalf("only the denied files are named and one attempt is counted: %+v", row)
		}
	})

	t.Run("engineer", func(t *testing.T) {
		f := newImplementWorkerFixture(t)
		ctx := t.Context()
		g := newTestScopeGit(t, implementFeature, false)
		rt := &implementRuntime{opts: Options{DB: f.db}, parentRef: implementParent, generation: 1}
		saves := 0
		rt.save = func(context.Context) (Result, error) { saves++; return Result{}, nil }
		rt.worktree = func() (*git.Worktree, error) { return g.worktree, nil }

		g.write(t, "tests/test_orders.py", "def test_tp_010_orders(): assert False\n")
		g.write(t, "app/orders.py", "def orders(): return None\n")
		res, err := rt.saveEngineerWork(ctx, rt.opts, testPrepOutput{Generation: 1}, "test_engineer")
		if err != nil || res.Outcome != "refused" || saves != 0 {
			t.Fatalf("a product change by the test engineer is refused and not saved: %+v %v saves=%d", res, err, saves)
		}
		var out testPrepOutput
		if err := json.Unmarshal(res.Output, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Reason, "`app/orders.py`") || strings.Contains(out.Reason, "tests/test_orders.py") || out.Record != "" {
			t.Fatalf("the refusal names only the product file and records no save: %+v", out)
		}

		g.repo.GitIn(g.worktree.Path(), "checkout", "--", "app/orders.py")
		g.write(t, ".github/workflows/ci.yml", "on: push\n")
		res, err = rt.saveEngineerWork(ctx, rt.opts, testPrepOutput{Generation: 1}, "test_engineer")
		if err != nil || res.Outcome != "saved" || saves != 1 {
			t.Fatalf("test and pipeline changes are saved: %+v %v saves=%d", res, err, saves)
		}
		if err := json.Unmarshal(res.Output, &out); err != nil || out.Record != testsSavedRecord("test_engineer", 1) {
			t.Fatalf("the save is recorded for the generation: %+v %v", out, err)
		}
	})
}

// The story worker's product fix on the feature branch is saved only when it
// changes product code alone; a change to a test or state file is refused,
// names the files and is not saved, and so is a fix without a change.
func TestImplementProductFixScopeIsRefused(t *testing.T) {
	f := newImplementWorkerFixture(t)
	ctx := t.Context()
	g := newTestScopeGit(t, implementFeature, false)
	rt := &implementRuntime{opts: Options{DB: f.db}, parentRef: implementParent, generation: 1}
	saves := 0
	rt.save = func(context.Context) (Result, error) { saves++; return Result{}, nil }
	rt.worktree = func() (*git.Worktree, error) { return g.worktree, nil }

	res, err := rt.saveProductFix(ctx, rt.opts, testPrepOutput{Generation: 1})
	if err != nil || res.Outcome != "refused" || saves != 0 {
		t.Fatalf("a fix without a change is refused: %+v %v saves=%d", res, err, saves)
	}
	g.write(t, "app/orders.py", "def orders(): return [1]\n")
	g.write(t, "tests/test_orders.py", "def test_tp_010_orders(): assert True\n")
	res, err = rt.saveProductFix(ctx, rt.opts, testPrepOutput{Generation: 1})
	var out testPrepOutput
	if err == nil {
		err = json.Unmarshal(res.Output, &out)
	}
	if err != nil || res.Outcome != "refused" || saves != 0 || !strings.Contains(out.Reason, "`tests/test_orders.py`") || strings.Contains(out.Reason, "app/orders.py") {
		t.Fatalf("a fix that touches a test is refused naming it: %+v %+v %v saves=%d", res, out, err, saves)
	}
	g.write(t, "tests/test_orders.py", "def test_tp_010_orders(): pass\n")
	res, err = rt.saveProductFix(ctx, rt.opts, testPrepOutput{Generation: 1})
	if err != nil || res.Outcome != "saved" || saves != 1 {
		t.Fatalf("a product-only fix is saved: %+v %v saves=%d", res, err, saves)
	}
}
