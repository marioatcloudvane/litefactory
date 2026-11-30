package store

import (
	"context"
	"fmt"
	"time"
)

// ListDuePlanGraphDispatches keeps Plan work visible independently of older
// heavy dispatches filling the general selection window. The daemon still
// checks the retained step's cost before lending protected capacity.
func (db *DB) ListDuePlanGraphDispatches(ctx context.Context, now time.Time, limit int) ([]GraphDispatch, error) {
	if limit <= 0 {
		return nil, graphInvariant("due dispatch limit must be positive")
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT `+graphDispatchColumns+` FROM graph_dispatches
		WHERE status='pending' AND due_at<=?
		AND instance_id IN (SELECT i.id FROM graph_instances i JOIN graph_definitions g ON g.id=i.definition_id WHERE g.mode='plan')
		ORDER BY due_at,id LIMIT ?`, FormatTime(now), limit)
	if err != nil {
		return nil, fmt.Errorf("store: list due Plan graph dispatches: %w", err)
	}
	defer rows.Close()
	var out []GraphDispatch
	for rows.Next() {
		dispatch, err := scanGraphDispatch(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan due Plan graph dispatch: %w", err)
		}
		out = append(out, dispatch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list due Plan graph dispatches: %w", err)
	}
	return out, nil
}
