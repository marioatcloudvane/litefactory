package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cloudvane/litefactory/internal/codex"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
)

const advisoryCleanupLimit = 30 * time.Second
const advisoryMetadataName = "workspace.json"

var errAdvisoryWorkspaceIntegrity = errors.New("advisory workspace preparation could not be recovered")

var advisoryRunName = regexp.MustCompile(`^(judge|task-advisory|brainstorm-scan)-[0-9]+$`)

// The record is private lifecycle bookkeeping, never provider-readable evidence.
// It is durable before WorktreeAdd so interrupted additions can be recovered.
type advisoryWorkspaceMetadata struct {
	Version int       `json:"version"`
	Kind    string    `json:"kind"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Clone   string    `json:"clone,omitempty"`
	Repo    string    `json:"repo"`
}

type advisoryWorkspaceOptions struct {
	paths  config.Paths
	kind   string
	git    *git.Binary
	logger *slog.Logger
}

// judgeWorkspace is one advisory invocation's private, locked evidence root.
// Only repo and context are granted to the provider; bookkeeping stays outside.
type judgeWorkspace struct {
	root, repo, context string
	commit, gap         string
	clone               *git.Clone
	binary              *git.Binary
	logger              *slog.Logger
	metadata            advisoryWorkspaceMetadata
	lock                *os.File
	mu                  sync.Mutex
	closed              bool
	closeErr            error
}

func advisoryRunLimit(kind string) time.Duration {
	if kind == "judge" {
		return 30 * time.Minute
	}
	return 2 * time.Hour
}

// Resolve the existing ancestors as well, since a fresh LF_HOME need not exist.
func advisoryCanonicalPath(name string) (string, error) {
	if !filepath.IsAbs(name) {
		return "", fmt.Errorf("advisory workspace requires an absolute path: %q", name)
	}
	current := filepath.Clean(name)
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if info, statErr := os.Lstat(current); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("unresolved advisory workspace symlink %s", current)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		tail = append(tail, filepath.Base(current))
		current = parent
	}
}

func openAdvisoryWorkspace(ctx context.Context, o advisoryWorkspaceOptions) (_ *judgeWorkspace, returnedErr error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.kind != "judge" && o.kind != "task-advisory" && o.kind != "brainstorm-scan" {
		return nil, errors.New("invalid advisory workspace kind")
	}
	home, err := advisoryCanonicalPath(o.paths.Home())
	if err != nil {
		return nil, err
	}
	parent, err := advisoryCanonicalPath(config.NewPaths(home).AdvisoryWorkspacesDir())
	if err != nil {
		return nil, err
	}
	if err = codex.ValidateAdvisoryWorkspace(home, parent); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	if err = advisoryPrivateDirectory(parent); err != nil {
		return nil, err
	}
	lockCtx, stopWaiting := context.WithTimeout(ctx, advisoryCleanupLimit)
	discovery, err := advisoryDiscoveryLock(lockCtx, filepath.Join(parent, "discovery.lock"))
	stopWaiting()
	if err != nil {
		return nil, err
	}
	defer func() { returnedErr = errors.Join(returnedErr, advisoryUnlock(discovery)) }()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	sweepCtx, cancel := context.WithTimeout(ctx, advisoryCleanupLimit)
	sweepAdvisoryWorkspaces(sweepCtx, parent, o.git, o.logger, time.Now())
	cancel()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp(parent, o.kind+"-")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiry := now.Add(advisoryRunLimit(o.kind))
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expiry) {
		expiry = deadline.UTC()
	}
	w := &judgeWorkspace{root: root, repo: filepath.Join(root, "repo"), context: filepath.Join(root, "context"), binary: o.git, logger: o.logger,
		metadata: advisoryWorkspaceMetadata{Version: 1, Kind: o.kind, Created: now, Expires: expiry, Repo: filepath.Join(root, "repo")}}
	defer func() {
		if returnedErr != nil {
			returnedErr = errors.Join(returnedErr, w.close(context.WithoutCancel(ctx)))
		}
	}()
	if w.lock, err = advisoryFileLock(filepath.Join(root, "run.lock"), false); err != nil {
		return nil, err
	}
	if err = w.writeMetadata(); err != nil {
		return nil, err
	}
	if err = os.Mkdir(w.context, 0o700); err != nil {
		return nil, err
	}
	return w, nil
}

func advisoryPrivateDirectory(name string) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0o700 || !ok || int64(stat.Uid) != int64(os.Getuid()) {
		return fmt.Errorf("unsafe advisory workspace directory %s: require an owned 0700 directory", name)
	}
	return nil
}

// NOFOLLOW and descriptor checks keep lock files from redirecting discovery.
func advisoryFileLock(name string, nonblocking bool) (*os.File, error) {
	//nolint:gosec // Feature-owned lock path; NOFOLLOW and descriptor checks refuse unsafe files.
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || !ok || int64(stat.Uid) != int64(os.Getuid()) {
		return nil, errors.Join(fmt.Errorf("unsafe advisory lock %s", name), f.Close())
	}
	flags := syscall.LOCK_EX
	if nonblocking {
		flags |= syscall.LOCK_NB
	}
	if err = syscall.Flock(int(f.Fd()), flags); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// Discovery may wait only within the caller deadline and the cleanup limit.
// Nonblocking flock avoids an uninterruptible kernel wait during cancellation.
func advisoryDiscoveryLock(ctx context.Context, name string) (*os.File, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, err := advisoryFileLock(name, true)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, err
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func advisoryUnlock(f *os.File) error {
	if f == nil {
		return nil
	}
	return errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close())
}

func (w *judgeWorkspace) writeMetadata() error {
	raw, err := json.Marshal(w.metadata)
	if err != nil {
		return err
	}
	if len(raw) > 8192 {
		return errors.New("advisory cleanup record exceeds bound")
	}
	f, err := os.CreateTemp(w.root, ".workspace-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.Write(raw)
	syncErr := f.Sync()
	if err = errors.Join(writeErr, syncErr, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(w.root, advisoryMetadataName)); err != nil {
		return err
	}
	dir, err := os.Open(w.root)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (w *judgeWorkspace) checkout(ctx context.Context, clone *git.Clone, commit string) error {
	// The clone association must survive even an interrupted WorktreeAdd.
	w.clone = clone
	canonical, err := advisoryCanonicalPath(clone.Path())
	if err != nil {
		return errors.Join(errAdvisoryWorkspaceIntegrity, err)
	}
	w.metadata.Clone = canonical
	if err := w.writeMetadata(); err != nil {
		return errors.Join(errAdvisoryWorkspaceIntegrity, err)
	}
	if _, err := clone.WorktreeAdd(ctx, w.repo, git.WorktreeAddOptions{Branch: commit, Detach: true}); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), advisoryCleanupLimit)
		defer cancel()
		if cleanupErr := w.removeRegistration(cleanupCtx); cleanupErr != nil {
			return errors.Join(errAdvisoryWorkspaceIntegrity, err, cleanupErr)
		}
		if cleanupErr := os.RemoveAll(w.repo); cleanupErr != nil {
			return errors.Join(errAdvisoryWorkspaceIntegrity, err, cleanupErr)
		}
		return err
	}
	w.commit = commit
	return nil
}

func (w *judgeWorkspace) removeRegistration(ctx context.Context) error {
	if w.metadata.Clone == "" {
		return nil
	}
	clone := w.clone
	if clone == nil {
		if w.binary == nil {
			return errors.New("advisory cleanup requires git for recorded checkout")
		}
		var err error
		clone, err = w.binary.Open(ctx, w.metadata.Clone)
		if err != nil {
			return fmt.Errorf("open advisory cleanup clone: %w", err)
		}
	}
	if info, err := os.Lstat(w.repo); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("advisory cleanup checkout is a symlink")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entries, err := clone.WorktreeList(ctx)
	if err != nil {
		return fmt.Errorf("list advisory cleanup registrations: %w", err)
	}
	for _, entry := range entries {
		if filepath.Clean(entry.Path) == w.repo {
			if err = clone.WorktreeRemove(ctx, w.repo, git.WorktreeRemoveOptions{Force: true}); err != nil {
				return fmt.Errorf("remove advisory checkout registration: %w", err)
			}
			return nil
		}
	}
	return nil
}

// Cleanup always has its own finite budget. A failed registration removal
// preserves the root and record; a later opener retries after taking the lock.
func (w *judgeWorkspace) close(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	w.closed = true
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), advisoryCleanupLimit)
	defer cancel()
	err := w.removeRegistration(cleanupCtx)
	if err == nil {
		err = w.removeFiles()
	}
	if err != nil && w.metadata.Version != 0 {
		if now := time.Now().UTC(); now.Before(w.metadata.Expires) {
			w.metadata.Expires = now
		}
		err = errors.Join(err, w.writeMetadata())
	}
	w.closeErr = errors.Join(err, advisoryUnlock(w.lock))
	w.lock = nil
	if w.closeErr != nil && w.logger != nil {
		w.logger.WarnContext(ctx, "advisory workspace cleanup retained for retry", "err", w.closeErr, "workspace", w.root)
	}
	return w.closeErr
}

func (w *judgeWorkspace) removeFiles() error {
	// Only this known context directory is made writable; never follow a link.
	contextInfo, contextErr := os.Lstat(w.context)
	if contextErr != nil && !errors.Is(contextErr, os.ErrNotExist) {
		return contextErr
	}
	if contextErr != nil || !contextInfo.IsDir() {
		return os.RemoveAll(w.root)
	}
	name := filepath.Join(w.context, "brainstorm")
	info, err := os.Lstat(name)
	if err == nil && info.IsDir() {
		//nolint:gosec // Restore only owner write on the known private context directory.
		if err = os.Chmod(name, info.Mode().Perm()|0o200); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(w.root)
}

func advisoryCleanupDiagnostic(ctx context.Context, logger *slog.Logger, name string, err error) {
	if logger != nil {
		logger.WarnContext(ctx, "advisory workspace recovery skipped", "workspace", name, "err", err)
	}
}

func sweepAdvisoryWorkspaces(ctx context.Context, parent string, binary *git.Binary, logger *slog.Logger, now time.Time) {
	defer func() {
		if err := ctx.Err(); err != nil {
			advisoryCleanupDiagnostic(ctx, logger, parent, err)
		}
	}()
	//nolint:gosec // Canonical, owned 0700 advisory parent validated before discovery.
	dir, err := os.Open(parent)
	if err != nil {
		advisoryCleanupDiagnostic(ctx, logger, parent, err)
		return
	}
	defer dir.Close()
	// Bound both discovery memory and work per opening. Remaining entries wait
	// for another opening; no broad recursive search or Git pruning is used.
	for ctx.Err() == nil {
		entries, readErr := dir.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			advisoryCleanupDiagnostic(ctx, logger, parent, readErr)
			return
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			if entry.Name() == "discovery.lock" {
				continue
			}
			name := filepath.Join(parent, entry.Name())
			if !advisoryRunName.MatchString(entry.Name()) {
				advisoryCleanupDiagnostic(ctx, logger, name, errors.New("unknown advisory entry"))
				continue
			}
			if err = advisoryPrivateDirectory(name); err != nil {
				advisoryCleanupDiagnostic(ctx, logger, name, err)
				continue
			}
			// Reject malformed records without creating or changing any entry.
			_, recordErr := readAdvisoryMetadata(name)
			if recordErr != nil && !errors.Is(recordErr, os.ErrNotExist) {
				advisoryCleanupDiagnostic(ctx, logger, name, recordErr)
				continue
			}
			info, statErr := os.Stat(name)
			if statErr != nil {
				advisoryCleanupDiagnostic(ctx, logger, name, statErr)
				continue
			}
			if errors.Is(recordErr, os.ErrNotExist) {
				kind := entry.Name()[:strings.LastIndex(entry.Name(), "-")]
				if now.Before(info.ModTime().Add(advisoryRunLimit(kind))) {
					// Creating a lock would refresh a young partial root's age
					// and postpone its reclamation on subsequent openings.
					continue
				}
			}
			lock, lockErr := advisoryFileLock(filepath.Join(name, "run.lock"), true)
			if errors.Is(lockErr, syscall.EWOULDBLOCK) || errors.Is(lockErr, syscall.EAGAIN) {
				continue
			}
			if lockErr != nil {
				advisoryCleanupDiagnostic(ctx, logger, name, lockErr)
				continue
			}
			recoverErr := recoverAdvisoryWorkspace(ctx, name, binary, now, info.ModTime())
			unlockErr := advisoryUnlock(lock)
			if err = errors.Join(recoverErr, unlockErr); err != nil {
				advisoryCleanupDiagnostic(ctx, logger, name, err)
			}
		}
		if errors.Is(readErr, io.EOF) || len(entries) == 0 {
			return
		}
	}
}

func recoverAdvisoryWorkspace(ctx context.Context, name string, binary *git.Binary, now, createdFallback time.Time) error {
	metadata, err := readAdvisoryMetadata(name)
	if errors.Is(err, os.ErrNotExist) {
		kind := filepath.Base(name)[:strings.LastIndex(filepath.Base(name), "-")]
		if now.Before(createdFallback.Add(advisoryRunLimit(kind))) {
			return nil
		}
		// Allocation is serialized and WorktreeAdd follows durable metadata. A
		// pre-record crash cannot have created a registered worktree.
		return os.RemoveAll(name)
	}
	if err != nil {
		return err
	}
	if now.Before(metadata.Expires) {
		return nil
	}
	w := &judgeWorkspace{root: name, repo: filepath.Join(name, "repo"), context: filepath.Join(name, "context"), binary: binary, metadata: metadata}
	if err = w.removeRegistration(ctx); err != nil {
		return err
	}
	return w.removeFiles()
}

func readAdvisoryMetadata(root string) (advisoryWorkspaceMetadata, error) {
	var m advisoryWorkspaceMetadata
	// NONBLOCK lets descriptor validation reject a FIFO without waiting for a writer.
	//nolint:gosec // Bounded private record; NOFOLLOW refuses links and descriptor validation precedes reads.
	f, err := os.OpenFile(filepath.Join(root, advisoryMetadataName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return m, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return m, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Size() > 8192 || info.Mode().Perm() != 0o600 || !ok || int64(stat.Uid) != int64(os.Getuid()) {
		return m, errors.New("unsafe advisory cleanup record")
	}
	decoder := json.NewDecoder(io.LimitReader(f, 8193))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&m); err != nil {
		return m, err
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return m, errors.New("invalid advisory cleanup record tail")
	}
	if m.Version != 1 || m.Created.IsZero() || m.Expires.IsZero() || !strings.HasPrefix(filepath.Base(root), m.Kind+"-") || m.Repo != filepath.Join(root, "repo") || m.Expires.After(m.Created.Add(advisoryRunLimit(m.Kind))) {
		return m, errors.New("invalid advisory cleanup record")
	}
	if m.Clone != "" {
		canonical, resolveErr := advisoryCanonicalPath(m.Clone)
		if resolveErr != nil {
			return m, resolveErr
		}
		if canonical != m.Clone || m.Clone == root || strings.HasPrefix(m.Clone, root+string(filepath.Separator)) {
			return m, errors.New("invalid advisory cleanup clone")
		}
	}
	return m, nil
}
