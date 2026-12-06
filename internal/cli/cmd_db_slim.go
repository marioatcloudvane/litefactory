package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/daemon"
	"github.com/cloudvane/litefactory/internal/factory/maintenance"
)

func newDBSlimCommand() *Command {
	return &Command{Name: "db slim", Usage: "db slim", Short: "One-off database slimming while the daemon is stopped",
		Long: "Moves repeated Plan history drafts and captured launch files into shared\ncontent-addressed blobs (verified to read back identically), drops the\nduplicate request copy of Validate shipping waivers, thins judge and waiver\nevidence of tasks closed and retired longer than settings.payload_retain_days,\nthen runs VACUUM. It refuses to run while the daemon holds its lock.\nMeter tables are not touched.",
		New:  func(_ *flag.FlagSet) Handler { return runDBSlim }}
}

func runDBSlim(ctx context.Context, env *Env, _ []string) (err error) {
	paths, err := config.Locate()
	if err != nil {
		return err
	}
	lock, err := daemon.AcquireLock(paths.LockPath())
	if err != nil {
		var running *daemon.AlreadyRunningError
		if errors.As(err, &running) {
			return Preconditionf("the daemon is running; stop it before `litefactory db slim`")
		}
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	rt, err := openRepoRuntime(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rt.close()) }()
	res, err := maintenance.New(rt.db).SlimDatabase(ctx, time.Now().UTC().AddDate(0, 0, -rt.cfg.Settings.PayloadRetainDays))
	c, p := res.Compacted, res.Pruned
	fmt.Fprintf(env.Stdout, "deduplicated: %d Plan history rows, %d launch captures, %d waivers (%d bytes)\n", c.PlanHistoryRows, c.LaunchRows, c.WaiverRows, c.BytesFreed)
	fmt.Fprintf(env.Stdout, "thinned: %d judge requests, %d waivers (%d bytes)\n", p.JudgeRequests, p.Waivers, p.BytesFreed)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "database: %d -> %d bytes\n", res.Size.Before, res.Size.After)
	return nil
}
