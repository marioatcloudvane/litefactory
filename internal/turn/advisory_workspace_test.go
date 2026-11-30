package turn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
)

func advisoryLifecycleOpen(t *testing.T, paths config.Paths, kind string, binary *git.Binary) *judgeWorkspace {
	t.Helper()
	w, err := openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: paths, kind: kind, git: binary})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.close(t.Context()); err != nil {
			t.Error(err)
		}
	})
	return w
}

func abandonAdvisory(t *testing.T, w *judgeWorkspace, expired bool) {
	t.Helper()
	if expired {
		w.metadata.Created = time.Now().Add(-3 * time.Hour).UTC()
		w.metadata.Expires = w.metadata.Created.Add(advisoryRunLimit(w.metadata.Kind))
	}
	if err := w.writeMetadata(); err != nil {
		t.Fatal(err)
	}
	if err := advisoryUnlock(w.lock); err != nil {
		t.Fatal(err)
	}
	w.lock = nil
	// Simulate process death: its close hook must not remove recovery evidence.
	w.closed = true
}

func TestAdvisoryWorkspaceLifetime(t *testing.T) {
	for _, kind := range []string{"judge", "task-advisory", "brainstorm-scan"} {
		t.Run(kind, func(t *testing.T) {
			paths := advisoryTestPaths(t)
			deadline := time.Now().Add(time.Minute)
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			w, err := openAdvisoryWorkspace(ctx, advisoryWorkspaceOptions{paths: paths, kind: kind})
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{filepath.Dir(w.root), w.root, w.context} {
				if err := advisoryPrivateDirectory(name); err != nil {
					t.Fatal(err)
				}
			}
			m, err := readAdvisoryMetadata(w.root)
			if err != nil || !m.Expires.Equal(deadline) || m.Kind != kind {
				t.Fatalf("deadline record %+v: %v", m, err)
			}
			cancel()
			if err = w.close(ctx); err != nil {
				t.Fatal(err)
			}
			if err = w.close(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(w.root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("closed root retained: %v", err)
			}
		})
	}
}

func TestAdvisoryRecoveryPreservesActiveAndUnexpired(t *testing.T) {
	paths := advisoryTestPaths(t)
	active := advisoryLifecycleOpen(t, paths, "judge", nil)
	active.metadata.Created = time.Now().Add(-time.Hour).UTC()
	active.metadata.Expires = active.metadata.Created.Add(advisoryRunLimit(active.metadata.Kind))
	if err := active.writeMetadata(); err != nil {
		t.Fatal(err)
	}
	unexpired := advisoryLifecycleOpen(t, paths, "task-advisory", nil)
	abandonAdvisory(t, unexpired, false)
	expired := advisoryLifecycleOpen(t, paths, "judge", nil)
	abandonAdvisory(t, expired, true)
	next := advisoryLifecycleOpen(t, paths, "brainstorm-scan", nil)
	for _, name := range []string{active.root, unexpired.root, next.root} {
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("preserved root %s: %v", name, err)
		}
	}
	if _, err := os.Stat(expired.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired abandoned root retained: %v", err)
	}
}

func TestAdvisoryRecoveryPartialCreationAndUnknownEntries(t *testing.T) {
	paths := advisoryTestPaths(t)
	initial := advisoryLifecycleOpen(t, paths, "judge", nil)
	parent := filepath.Dir(initial.root)
	// A crash before either lock or metadata still expires on the next open.
	partial := filepath.Join(parent, "judge-12345")
	if err := os.Mkdir(partial, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(partial, old, old); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(parent, "owner-notes")
	if err := os.WriteFile(unknown, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	malformed := filepath.Join(parent, "judge-12346")
	if err := os.Mkdir(malformed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(malformed, advisoryMetadataName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(parent, "judge-12347")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	recordLink := filepath.Join(parent, "judge-12348")
	if err := os.Mkdir(recordLink, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unknown, filepath.Join(recordLink, advisoryMetadataName)); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	next, err := openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: paths, kind: "judge", logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.close(t.Context()) }()
	if _, err = os.Stat(partial); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-lock crash root retained: %v", err)
	}
	for _, name := range []string{unknown, malformed, link, recordLink, outside} {
		if _, err = os.Lstat(name); err != nil {
			t.Fatalf("unrelated or unsafe entry changed %s: %v", name, err)
		}
	}
	contents, err := os.ReadDir(malformed)
	if err != nil || len(contents) != 1 || contents[0].Name() != advisoryMetadataName {
		t.Fatalf("malformed entry was changed: %v %v", contents, err)
	}
	if !strings.Contains(log.String(), "recovery skipped") {
		t.Fatalf("missing recovery diagnostics: %s", log.String())
	}
}

func TestAdvisoryRecoveryPagesPastUnrelatedEntries(t *testing.T) {
	paths := advisoryTestPaths(t)
	initial := advisoryLifecycleOpen(t, paths, "judge", nil)
	for i := 0; i < 140; i++ {
		if err := os.WriteFile(filepath.Join(filepath.Dir(initial.root), fmt.Sprintf("unrelated-%03d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expired := advisoryLifecycleOpen(t, paths, "judge", nil)
	abandonAdvisory(t, expired, true)
	advisoryLifecycleOpen(t, paths, "judge", nil)
	if _, err := os.Stat(expired.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired entry after discovery page retained: %v", err)
	}
}

func TestAdvisoryRecoveryExactGitRegistration(t *testing.T) {
	paths := advisoryTestPaths(t)
	repo := gittest.New(t)
	binary, err := git.Resolve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	clone, err := binary.Open(t.Context(), repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := clone.RevParse(t.Context(), "HEAD", git.RevParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w := advisoryLifecycleOpen(t, paths, "judge", binary)
	// Simulate a crash after Git adds its registration but before the caller
	// receives the checkout: only the already durable association is present.
	w.metadata.Clone = clone.Path()
	if err = w.writeMetadata(); err != nil {
		t.Fatal(err)
	}
	if _, err = clone.WorktreeAdd(t.Context(), w.repo, git.WorktreeAddOptions{Branch: commit, Detach: true}); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(t.TempDir(), "other")
	if _, err = clone.WorktreeAdd(t.Context(), unrelated, git.WorktreeAddOptions{Branch: commit, Detach: true}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clone.WorktreeRemove(t.Context(), unrelated, git.WorktreeRemoveOptions{Force: true}) }()
	abandonAdvisory(t, w, true)
	advisoryLifecycleOpen(t, paths, "judge", binary)
	entries, err := clone.WorktreeList(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var other bool
	for _, entry := range entries {
		if entry.Path == w.repo {
			t.Fatalf("abandoned registration retained: %+v", entries)
		}
		if filepath.Base(entry.Path) == "other" {
			other = true
		}
	}
	if !other {
		t.Fatalf("unrelated checkout removed: %+v", entries)
	}
	if _, err = os.Stat(w.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned root retained: %v", err)
	}
}

func TestAdvisoryDiscoveryLockCancellation(t *testing.T) {
	paths := advisoryTestPaths(t)
	w := advisoryLifecycleOpen(t, paths, "judge", nil)
	lock, err := advisoryFileLock(filepath.Join(filepath.Dir(w.root), "discovery.lock"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = advisoryUnlock(lock) }()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err = openAdvisoryWorkspace(ctx, advisoryWorkspaceOptions{paths: paths, kind: "judge"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled discovery contention: %v", err)
	}

}

func TestAdvisoryCanonicalPathRefusesDanglingAncestors(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Join(root, "missing"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := advisoryCanonicalPath(filepath.Join(link, "home")); err == nil {
		t.Fatal("dangling ancestor accepted")
	}
}

func TestAdvisoryWorkspaceRejectsUnsafeLayout(t *testing.T) {
	if _, err := openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: config.NewPaths(t.TempDir()), kind: "judge"}); err == nil {
		t.Fatal("temporary workspace layout accepted")
	}
	paths := advisoryTestPaths(t)
	home, err := advisoryCanonicalPath(paths.Home())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := advisoryCanonicalPath(config.NewPaths(home).AdvisoryWorkspacesDir())
	if err != nil {
		t.Fatal(err)
	}
	// A nonprivate shared parent is refused before any run is allocated.
	if err = os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(parent, 0o700) }()
	if _, err = openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: paths, kind: "judge"}); err == nil {
		t.Fatal("shared parent accepted")
	}
}

func TestAdvisoryConcurrentOpen(t *testing.T) {
	paths := advisoryTestPaths(t)
	type opened struct {
		workspace *judgeWorkspace
		err       error
	}
	ready := make(chan opened, 4)
	release := make(chan struct{})
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		// Four bounded test workers exit after the release rendezvous and close.
		go func() {
			w, err := openAdvisoryWorkspace(t.Context(), advisoryWorkspaceOptions{paths: paths, kind: "judge"})
			ready <- opened{w, err}
			<-release
			if err == nil {
				err = w.close(t.Context())
			}
			done <- err
		}()
	}
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	var roots []string
	for i := 0; i < 4; i++ {
		select {
		case result := <-ready:
			if result.err != nil {
				t.Fatal(result.err)
			}
			roots = append(roots, result.workspace.root)
		case <-time.After(5 * time.Second):
			t.Fatal("waiting for concurrent advisory openings")
		}
	}
	for _, root := range roots {
		if _, err := os.Stat(root); err != nil {
			t.Fatalf("active concurrent root removed: %v", err)
		}
	}
	close(release)
	// Disable the deferred close after the successful release.
	released = true
	for i := 0; i < 4; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waiting for concurrent advisory close")
		}
	}
}

func TestAdvisoryCleanupDoesNotFollowContextSymlinks(t *testing.T) {
	for _, linkContext := range []bool{false, true} {
		t.Run(fmt.Sprint(linkContext), func(t *testing.T) {
			w := advisoryLifecycleOpen(t, advisoryTestPaths(t), "brainstorm-scan", nil)
			outside := t.TempDir()
			protected := filepath.Join(outside, "brainstorm")
			if err := os.Mkdir(protected, 0o500); err != nil {
				t.Fatal(err)
			}
			if linkContext {
				if err := os.Remove(w.context); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, w.context); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(protected, filepath.Join(w.context, "brainstorm")); err != nil {
				t.Fatal(err)
			}
			if err := w.close(t.Context()); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(protected)
			if err != nil || info.Mode().Perm() != 0o500 {
				t.Fatalf("outside context changed: %v %v", info, err)
			}
		})
	}
}

func TestAdvisoryRecoveryPreservesPartialCreationAge(t *testing.T) {
	paths := advisoryTestPaths(t)
	active := advisoryLifecycleOpen(t, paths, "judge", nil)
	parent := filepath.Dir(active.root)
	partial := filepath.Join(parent, "judge-12349")
	if err := os.Mkdir(partial, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	created := now.Add(-29 * time.Minute)
	if err := os.Chtimes(partial, created, created); err != nil {
		t.Fatal(err)
	}
	sweepAdvisoryWorkspaces(t.Context(), parent, nil, nil, now)
	info, err := os.Stat(partial)
	if err != nil || !info.ModTime().Equal(created) {
		t.Fatalf("young partial root age changed: %v %v", info, err)
	}
	if _, err = os.Stat(filepath.Join(partial, "run.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("young partial root was mutated: %v", err)
	}
	sweepAdvisoryWorkspaces(t.Context(), parent, nil, nil, now.Add(2*time.Minute))
	if _, err = os.Stat(partial); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired partial root retained after earlier opening: %v", err)
	}
}
