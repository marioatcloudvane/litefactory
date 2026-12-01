package maintenance

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// SlimResult reports the one-off database slimming.
type SlimResult struct {
	Compacted store.PayloadCompactResult
	Pruned    store.PayloadPruneResult
	Size      store.CompactResult
}

// SlimDatabase converts rows written before payload deduplication, thins heavy
// payloads of tasks closed and retired before cutoff, and then runs VACUUM. The
// caller holds the daemon lock: this runs only while the daemon is stopped.
func (s *Service) SlimDatabase(ctx context.Context, cutoff time.Time) (SlimResult, error) {
	var out SlimResult
	var err error
	if out.Compacted, err = s.db.CompactStoredPayloads(ctx); err != nil {
		return out, fmt.Errorf("compact stored payloads: %w", err)
	}
	if out.Pruned, err = s.db.PrunePayloads(ctx, cutoff); err != nil {
		return out, fmt.Errorf("prune payloads: %w", err)
	}
	if out.Size, err = s.db.Compact(ctx); err != nil {
		return out, fmt.Errorf("vacuum: %w", err)
	}
	return out, nil
}
