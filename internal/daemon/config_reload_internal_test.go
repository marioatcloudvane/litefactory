package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/turn"
)

type modelRecorder struct {
	turn.Runner
	model string
}

func (m *modelRecorder) SetModel(model string) { m.model = model }

type reloadFixture struct {
	t      *testing.T
	paths  config.Paths
	text   string
	logs   *bytes.Buffer
	runner *modelRecorder
	d      *Daemon
}

func newReloadFixture(t *testing.T) *reloadFixture {
	t.Helper()
	paths := config.NewPaths(t.TempDir())
	f := &reloadFixture{t: t, paths: paths, text: string(config.DefaultFileContents()), logs: &bytes.Buffer{}, runner: &modelRecorder{}}
	f.write(f.text)
	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatal(err)
	}
	f.d = &Daemon{
		log:      slog.New(slog.NewJSONHandler(f.logs, nil)),
		schedule: newDiscoverySchedule(time.Duration(cfg.Settings.PollIntervalMinutes) * time.Minute),
		reload:   newConfigReload(paths, cfg, turn.RunnerSet{agent.Kind(config.KindClaude): f.runner}),
	}
	return f
}

func (f *reloadFixture) write(text string) {
	f.t.Helper()
	if err := os.WriteFile(f.paths.ConfigPath(), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// edit rewrites one setting line and reloads through the SIGHUP path, which
// does not depend on the file system's modification-time resolution.
func (f *reloadFixture) edit(pattern, replacement string) {
	f.t.Helper()
	re := regexp.MustCompile(pattern)
	if !re.MatchString(f.text) {
		f.t.Fatalf("pattern %q not in the default configuration:\n%s", pattern, f.text)
	}
	f.text = re.ReplaceAllString(f.text, replacement)
	f.write(f.text)
	f.d.reload.hup.Store(true)
	f.d.reloadConfig(context.Background())
}

func TestConfigReloadAppliesALiveChange(t *testing.T) {
	f := newReloadFixture(t)
	f.edit(`(?m)^(\s*)poll_interval_minutes: \d+`, "${1}poll_interval_minutes: 30")
	f.edit(`(?m)^(\s*)balanced: "?sonnet"?`, `${1}balanced: "sonnet-next"`)
	if got := f.d.schedule.Interval(); got != 30*time.Minute {
		t.Fatalf("discovery interval = %v, want 30m\n%s", got, f.logs)
	}
	if got := f.d.reload.liveTiers().ModelByTier[config.KindClaude][config.TierBalanced]; got != "sonnet-next" {
		t.Fatalf("live balanced tier = %q", got)
	}
	if f.runner.model != "sonnet-next" {
		t.Fatalf("runner model = %q, want the reloaded balanced model", f.runner.model)
	}
	if !strings.Contains(f.logs.String(), "live settings applied") {
		t.Fatalf("no reload line:\n%s", f.logs)
	}
}

func TestConfigReloadRejectsAnInvalidFile(t *testing.T) {
	f := newReloadFixture(t)
	before := f.d.schedule.Interval()
	f.edit(`(?m)^(\s*)poll_interval_minutes: \d+`, "${1}poll_interval_minutes: 0")
	if got := f.d.schedule.Interval(); got != before {
		t.Fatalf("an invalid file changed the interval to %v", got)
	}
	if !strings.Contains(f.logs.String(), `"level":"ERROR","msg":"config reload rejected`) {
		t.Fatalf("no rejection logged:\n%s", f.logs)
	}
}

func TestConfigReloadLeavesRestartOnlySettings(t *testing.T) {
	f := newReloadFixture(t)
	f.edit(`(?m)^(\s*)max_concurrent_runs: \d+`, "${1}max_concurrent_runs: 7")
	if f.d.reload.applied.Settings.MaxConcurrentRuns == 7 {
		t.Fatal("a restart-only setting was applied")
	}
	if !strings.Contains(f.logs.String(), "needs a restart") || !strings.Contains(f.logs.String(), "settings.max_concurrent_runs") {
		t.Fatalf("restart-only change not reported:\n%s", f.logs)
	}
}

func TestConfigReloadFollowsTheFileModificationTime(t *testing.T) {
	f := newReloadFixture(t)
	f.text = regexp.MustCompile(`(?m)^(\s*)poll_interval_minutes: \d+`).ReplaceAllString(f.text, "${1}poll_interval_minutes: 45")
	f.write(f.text)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(f.paths.ConfigPath(), later, later); err != nil {
		t.Fatal(err)
	}
	f.d.reloadConfig(context.Background())
	if got := f.d.schedule.Interval(); got != 45*time.Minute {
		t.Fatalf("discovery interval = %v after the file changed", got)
	}
}
