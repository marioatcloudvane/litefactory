package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A guard that trips cleans the factory Go build caches first; when that frees
// enough space no run is held and nothing is logged as a hold.
func TestLowDiskCleansGoCacheBeforeHolding(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	free := uint64(1 << 30)
	var cleaned []string
	d := &Daemon{minFreeDiskBytes: 2 << 30, diskPath: "/fixture/factory", log: slog.New(slog.NewTextHandler(&logs, nil)),
		freeDiskBytes: func(string) (uint64, error) { return free, nil },
		goCacheDirs:   []string{"/fixture/main", "/fixture/reviewer"},
		cleanGoCache: func(_ context.Context, dir string) error {
			cleaned = append(cleaned, dir)
			free = 5 << 30
			return nil
		}}
	if d.lowDisk(t.Context()) {
		t.Fatalf("held after the cache cleanup freed enough space\nlogs:\n%s", logs.String())
	}
	if strings.Join(cleaned, ",") != "/fixture/main,/fixture/reviewer" {
		t.Fatalf("cleaned %q, want both factory caches", cleaned)
	}
	if strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "cleaned the factory Go build cache") {
		t.Fatalf("unexpected logs:\n%s", logs.String())
	}
	if o := d.diskStatus(); o.Held || o.AutomaticCleanup != "go_build_cache" {
		t.Fatalf("observation %+v", o)
	}
}

// Still low after cleaning: the cache is cleaned once, runs hold, the WARN
// names free and required GB once, and the owner gets one disk_low opening.
// When space returns the owner gets one recovery notice.
func TestLowDiskHoldNotifiesOnceAndRecovers(t *testing.T) {
	t.Parallel()
	d, _, at := alertDaemonFixture(t)
	var logs bytes.Buffer
	d.log = slog.New(slog.NewTextHandler(&logs, nil))
	free := uint64(50)
	d.freeDiskBytes = func(string) (uint64, error) { return free, nil }
	cleans := 0
	d.goCacheDirs = []string{"/fixture/main"}
	d.cleanGoCache = func(context.Context, string) error { cleans++; return nil }
	ctx := t.Context()
	for i := range 4 {
		step := at.Add(time.Duration(i) * time.Minute)
		if !d.lowDisk(ctx) {
			t.Fatal("not held while still below the threshold after cleaning")
		}
		if err := d.observeAlerts(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	if cleans != 1 {
		t.Fatalf("cache cleaned %d times in one incident, want 1", cleans)
	}
	if n := strings.Count(logs.String(), "free disk space below threshold"); n != 1 || !strings.Contains(logs.String(), "free_gb=0.0") || !strings.Contains(logs.String(), "required_gb=0.0") {
		t.Fatalf("hold WARN logged %d times, want once with GB\nlogs:\n%s", n, logs.String())
	}
	if got := diskNotices(t, d, "opening"); got != 1 {
		t.Fatalf("disk_low openings = %d, want 1", got)
	}

	free = 200
	for i := range 4 {
		if d.lowDisk(ctx) {
			t.Fatal("held after space returned")
		}
		if err := d.observeAlerts(ctx, at.Add(time.Duration(10+i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if got := diskNotices(t, d, "clear"); got != 1 {
		t.Fatalf("disk_low recovery notices = %d, want 1", got)
	}
	if n := strings.Count(logs.String(), "free disk space back above threshold"); n != 1 {
		t.Fatalf("recovery logged %d times, want once\nlogs:\n%s", n, logs.String())
	}

	// A new incident cleans the cache again.
	free = 50
	d.lowDisk(ctx)
	if cleans != 2 {
		t.Fatalf("a new incident did not clean the cache again: %d", cleans)
	}
}

func diskNotices(t *testing.T, d *Daemon, kind string) int {
	t.Helper()
	ledger, err := d.db.ReadAlerts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, note := range ledger.Notifications {
		if note.Rule == "disk_low" && note.Kind == kind {
			n++
		}
	}
	return n
}

func TestGoCleanCacheEmptiesTheGivenCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "0a", "0a1b-d")
	if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := goCleanCache(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Fatalf("cache entry survived go clean -cache: %v", err)
	}
}
