package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// Pass summary counters the payload retention step adds to the archive pass.
const (
	PayloadPrunedJudgeRequests = "payload_pruned_judge_requests"
	PayloadPrunedWaivers       = "payload_pruned_waivers"
)

// PayloadPruner is the store view the retention step needs.
type PayloadPruner interface {
	PrunePayloads(ctx context.Context, cutoff time.Time) (store.PayloadPruneResult, error)
}

// PayloadRetentionOptions configures the payload retention pass-start step.
type PayloadRetentionOptions struct {
	Store PayloadPruner
	// RetainDays is settings.payload_retain_days.
	RetainDays int
	Logger     *slog.Logger
}

// NewPayloadRetentionStep returns the daily step that thins heavy payloads of
// tasks closed and retired more than RetainDays ago. Rows stay; only evidence
// bodies are replaced by summaries. When it frees anything the pass compacts.
func NewPayloadRetentionStep(opts PayloadRetentionOptions) ArchiveStep {
	return ArchiveStep{Name: "payload_retention", Run: func(ctx context.Context, pass *ArchivePass) error {
		if opts.Store == nil || opts.RetainDays < 1 {
			return nil
		}
		log := opts.Logger
		if log == nil {
			log = slog.New(slog.DiscardHandler)
		}
		res, err := opts.Store.PrunePayloads(ctx, pass.Now.AddDate(0, 0, -opts.RetainDays))
		if pass.Sweep.Counts == nil {
			pass.Sweep.Counts = map[string]int{}
		}
		pass.Sweep.Counts[PayloadPrunedJudgeRequests] += res.JudgeRequests
		pass.Sweep.Counts[PayloadPrunedWaivers] += res.Waivers
		if res.BytesFreed > 0 {
			pass.Sweep.DeletedAny = true
		}
		log.InfoContext(ctx, "payload retention", slog.String("sweep", pass.Sweep.ID), slog.Int("judge_requests", res.JudgeRequests), slog.Int("waivers", res.Waivers), slog.Int64("bytes_freed", res.BytesFreed))
		return err
	}}
}
