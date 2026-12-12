package config

import (
	"bytes"
	"slices"
	"testing"
)

func TestReloadDiffSeparatesLiveFromRestartOnlyKeys(t *testing.T) {
	t.Parallel()
	load := func() *Config {
		cfg, err := Decode(bytes.NewReader(DefaultFileContents()))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	running, next := load(), load()
	if live, restart := ReloadDiff(running, next); len(live) != 0 || len(restart) != 0 {
		t.Fatalf("identical configurations differ: live %v, restart %v", live, restart)
	}
	next.Tiers.ModelByTier[KindClaude][TierFlagship] = "a-newer-model"
	next.Settings.PollIntervalMinutes = 30
	next.Settings.MaxConcurrentRuns = running.Settings.MaxConcurrentRuns + 1
	next.Webhook.Listen = "127.0.0.1:9999"
	live, restart := ReloadDiff(running, next)
	if !slices.Equal(live, []string{"settings.poll_interval_minutes", "tiers"}) {
		t.Fatalf("live = %v", live)
	}
	if !slices.Equal(restart, []string{"settings.max_concurrent_runs", "webhook.listen"}) {
		t.Fatalf("restart = %v", restart)
	}
	if running.Tiers.ModelByTier[KindClaude][TierFlagship] == "a-newer-model" {
		t.Fatal("the running configuration was changed")
	}
}
