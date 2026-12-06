package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/cloudvane/litefactory/internal/bugchecks"
)

// diskIncident tracks one low-disk incident: from the first reading below
// min_free_disk_gb until free space is back. The Go build caches are cleaned
// at most once per incident and the hold is logged once, not every tick. The
// owner notice and its recovery notice are the disk_low factory alert.
type diskIncident struct {
	mu      sync.Mutex
	cleaned bool
	held    bool
}

// readFreeDisk reads free space on the guarded volume. Below the threshold it
// first cleans the factory Go build caches and reads again, so a hold only
// starts when cleaning did not bring the volume back above the minimum.
func (d *Daemon) readFreeDisk(ctx context.Context) (uint64, error) {
	read := d.freeDiskBytes
	if read == nil {
		read = bugchecks.FreeDiskBytes
	}
	free, err := read(d.diskPath)
	if err != nil || d.minFreeDiskBytes == 0 {
		return free, err
	}
	in := &d.diskIncident
	in.mu.Lock()
	defer in.mu.Unlock()
	if free >= d.minFreeDiskBytes {
		d.endDiskIncident(ctx, free)
		return free, nil
	}
	if !in.cleaned && len(d.goCacheDirs) > 0 {
		in.cleaned = true
		before := free
		d.cleanGoCaches(ctx)
		if after, err := read(d.diskPath); err == nil {
			free = after
		}
		d.log.InfoContext(ctx, "low free disk: cleaned the factory Go build cache",
			slog.String("free_before_gb", gib(before)), slog.String("free_after_gb", gib(free)),
			slog.String("required_gb", gib(d.minFreeDiskBytes)))
		if free >= d.minFreeDiskBytes {
			d.endDiskIncident(ctx, free)
			return free, nil
		}
	}
	if !in.held {
		in.held = true
		d.log.WarnContext(ctx, "free disk space below threshold; no run starts until space is freed",
			slog.String("path", d.diskPath),
			slog.String("free_gb", gib(free)),
			slog.String("required_gb", gib(d.minFreeDiskBytes)),
			slog.Uint64("free_bytes", free),
			slog.Uint64("required_bytes", d.minFreeDiskBytes),
			slog.Bool("go_cache_cleaned", in.cleaned))
	}
	return free, nil
}

// endDiskIncident closes the current incident; the caller holds the lock.
func (d *Daemon) endDiskIncident(ctx context.Context, free uint64) {
	in := &d.diskIncident
	if in.held {
		d.log.InfoContext(ctx, "free disk space back above threshold; runs start again",
			slog.String("path", d.diskPath), slog.String("free_gb", gib(free)),
			slog.String("required_gb", gib(d.minFreeDiskBytes)))
	}
	in.held, in.cleaned = false, false
}

// cleanGoCaches empties each factory Go build cache. A failure is logged and
// leaves the hold decision to the free-space reading that follows.
func (d *Daemon) cleanGoCaches(ctx context.Context) {
	clean := d.cleanGoCache
	if clean == nil {
		clean = goCleanCache
	}
	for _, dir := range d.goCacheDirs {
		if err := clean(ctx, dir); err != nil {
			d.log.WarnContext(ctx, "low free disk: cleaning the Go build cache failed",
				slog.String("cache", dir), slog.Any("error", err))
		}
	}
}

// goCleanCache runs `go clean -cache` against one cache directory. Go treats a
// missing entry as a cache miss, so a build running at the same time rebuilds
// what it needs instead of failing.
func goCleanCache(ctx context.Context, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "clean", "-cache")
	env := make([]string, 0, len(os.Environ())+2)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GOCACHE=") && !strings.HasPrefix(e, "GOCACHEPROG=") {
			env = append(env, e)
		}
	}
	env = append(env, "GOCACHE="+dir, "GOCACHEPROG=")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go clean -cache: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func gib(b uint64) string { return fmt.Sprintf("%.1f", float64(b)/(1<<30)) }
