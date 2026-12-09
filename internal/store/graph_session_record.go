package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// LatestSessionGraphRecord reads the newest typed record of any graph instance
// of a session, so a record outlives the instance that wrote it. It supplies no
// dispatch, approval or delivery authority.
func (db *DB) LatestSessionGraphRecord(ctx context.Context, sessionID int64, record string) (json.RawMessage, error) {
	if sessionID < 1 || record == "" || len(record) > 256 {
		return nil, graphInvariant("invalid session graph record binding")
	}
	var raw []byte
	err := db.sql.QueryRowContext(ctx, `SELECT o.payload FROM graph_outputs o JOIN graph_node_attempts a ON a.id=o.node_attempt_id JOIN graph_instances i ON i.id=a.instance_id WHERE i.session_id=? AND o.kind='json' AND json_valid(CAST(o.payload AS TEXT)) AND json_extract(CAST(o.payload AS TEXT),'$.record')=? ORDER BY o.id DESC LIMIT 1`, sessionID, record).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: latest session graph record: %w", err)
	}
	return json.RawMessage(raw), nil
}
