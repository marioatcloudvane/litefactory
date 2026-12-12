package daemon

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/turn"
)

// configReload re-reads config.yaml while the daemon runs: on SIGHUP, and on
// the heartbeat after the file's modification time changed. Only
// [config.LiveKeys] are applied; any other changed key is logged as needing a
// restart and left as it was started. A file that does not load is refused and
// the running configuration stays. All of it runs on the heartbeat goroutine.
type configReload struct {
	paths config.Paths
	// started is the configuration the daemon was started with; restart-only
	// keys are always compared against it.
	started *config.Config
	// applied is the last configuration whose live keys were applied.
	applied *config.Config
	modTime time.Time
	hup     atomic.Bool

	tiers   atomic.Pointer[config.Tiers]
	runners turn.RunnerSet
}

// modelSetter is the runner half of a live model change.
type modelSetter interface{ SetModel(string) }

func newConfigReload(paths config.Paths, cfg *config.Config, runners turn.RunnerSet) *configReload {
	r := &configReload{paths: paths, started: cfg, applied: cfg, runners: runners}
	if info, err := os.Stat(paths.ConfigPath()); err == nil {
		r.modTime = info.ModTime()
	}
	tiers := copyDeliveryTiers(cfg.Tiers)
	r.tiers.Store(&tiers)
	return r
}

// liveTiers is turn.Options.LiveTiers: a private copy of the tier table in force.
func (r *configReload) liveTiers() config.Tiers { return copyDeliveryTiers(*r.tiers.Load()) }

// watchHangup asks for a reload on every SIGHUP until ctx ends. Registering
// the signal also keeps SIGHUP from terminating the daemon.
func (r *configReload) watchHangup(ctx context.Context) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		defer signal.Stop(hup)
		for {
			select {
			case <-ctx.Done():
				return
			case <-hup:
				r.hup.Store(true)
			}
		}
	}()
}

// reloadConfig applies a changed config.yaml when SIGHUP asked for it or the
// file's modification time moved. It never fails the heartbeat.
func (d *Daemon) reloadConfig(ctx context.Context) {
	r := d.reload
	if r == nil {
		return
	}
	asked := r.hup.Swap(false)
	info, err := os.Stat(r.paths.ConfigPath())
	if err != nil {
		if asked {
			d.log.ErrorContext(ctx, "config reload rejected; the running configuration stays", slog.Any("error", err))
		}
		return
	}
	if !asked && info.ModTime().Equal(r.modTime) {
		return
	}
	r.modTime = info.ModTime()
	next, err := config.Load(r.paths)
	if err != nil {
		d.log.ErrorContext(ctx, "config reload rejected; the running configuration stays", slog.Any("error", err))
		return
	}
	if _, restart := config.ReloadDiff(r.started, next); len(restart) > 0 {
		d.log.WarnContext(ctx, "config change needs a restart; left unchanged until then", slog.Any("keys", restart))
	}
	live, _ := config.ReloadDiff(r.applied, next)
	if len(live) == 0 {
		d.log.InfoContext(ctx, "config reloaded; no live setting changed")
		return
	}
	tiers := copyDeliveryTiers(next.Tiers)
	r.tiers.Store(&tiers)
	r.setModel(config.KindClaude, next)
	r.setModel(config.KindCodex, next)
	s := next.Settings
	d.schedule.SetIntervals(time.Duration(s.PollIntervalMinutes)*time.Minute,
		time.Duration(s.WebhookSweepMinutes)*time.Minute, time.Duration(s.WebhookHealthyMinutes)*time.Minute)
	r.applied = next
	d.log.InfoContext(ctx, "config reloaded; live settings applied", slog.Any("keys", live))
}

// setModel points a configured runner at its agent's model tier in next.
// Validation has already proved the tier resolves.
func (r *configReload) setModel(kind config.Kind, next *config.Config) {
	var tier config.Tier
	switch {
	case kind == config.KindClaude && next.Agents.Claude != nil:
		tier = next.Agents.Claude.ModelTier
	case kind == config.KindCodex && next.Agents.Codex != nil:
		tier = next.Agents.Codex.ModelTier
	default:
		return
	}
	model, ok := next.Tiers.ResolveModel(kind, tier)
	if !ok || model == "" {
		return
	}
	if runner, ok := r.runners[agent.Kind(kind)].(modelSetter); ok {
		runner.SetModel(model)
	}
}
