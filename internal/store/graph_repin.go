package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// GraphRepin moves a running instance onto the installed workflow definition
// when its graph dispatch enters the next node. Node is where the instance
// continues: its current node when the new graph still declares it, otherwise
// the new graph's start.
type GraphRepin struct {
	SessionID, TriggerID          int64
	Team, Path, Digest            string
	TeamSnapshotDigest            string
	ProfileVersion                int
	Node                          string
	ContentDigest, TopologyDigest string
	Files                         []byte
	Provenance                    WorkflowProvenance
}

// ErrGraphNodeActive keeps the pin: a node of the instance is executing now or
// an owner reply is still bound to the launch that asked.
var ErrGraphNodeActive = errors.New("a graph node is executing or awaits its owner reply; its definition stays pinned until the next node boundary")

// RepinGraphDispatch re-pins the instance of a graph dispatch to a new
// definition and capture, and points the dispatch at them. It never touches an
// instance with a pending or running node attempt. A moved node is recorded as
// a "graph_updated" transition, which the owner sees as a notice.
func (db *DB) RepinGraphDispatch(ctx context.Context, in GraphRepin) (launchID int64, err error) {
	dispatchID, ok := GraphTriggerDispatch(in.TriggerID)
	digest, decodeErr := hex.DecodeString(in.Digest)
	if !ok || in.SessionID < 1 || in.Node == "" || in.Team == "" || in.ProfileVersion < 1 || decodeErr != nil || len(digest) != 32 || !validGraphPath(in.Path) || len(in.Files) == 0 || len(in.Files) > 16<<20 {
		return 0, graphInvariant("invalid graph repin")
	}
	metadata, err := serializedWorkflowProvenance(in.Provenance)
	if err != nil {
		return 0, err
	}
	err = db.withTx(ctx, func(tx *sql.Tx) error {
		dispatch, e := scanGraphDispatch(tx.QueryRowContext(ctx, `SELECT `+graphDispatchColumns+` FROM graph_dispatches WHERE id=? AND session_id=?`, dispatchID, in.SessionID))
		if e != nil {
			return e
		}
		instance, e := scanGraphInstance(tx.QueryRowContext(ctx, `SELECT `+graphInstanceColumns+` FROM graph_instances WHERE id=?`, dispatch.InstanceID))
		if e != nil {
			return e
		}
		if instance.Status != GraphRunning || instance.CurrentNode != dispatch.Node || (dispatch.Status != "pending" && dispatch.Status != "reserved" && dispatch.Status != "running") {
			return graphInvariant("graph repin needs the open dispatch of a running instance")
		}
		// An open owner wait binds the reply to the launch that asked, so the
		// instance moves only once the reply has been consumed.
		var active bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM graph_node_attempts WHERE instance_id=? AND status IN ('pending','running')) OR EXISTS(SELECT 1 FROM graph_owner_waits WHERE instance_id=? AND state IN ('waiting','claimed','allocated'))`, instance.ID, instance.ID).Scan(&active); e != nil {
			return e
		}
		if active {
			return ErrGraphNodeActive
		}
		// The new pin keeps the instance's mode and workflow binding.
		if _, e = tx.ExecContext(ctx, `INSERT INTO graph_definitions(team,mode,workflow,profile_version,path,digest,team_snapshot_digest,created_at) SELECT ?,mode,workflow,?,?,?,?,? FROM graph_definitions WHERE id=? ON CONFLICT(team,mode,digest) DO NOTHING`, in.Team, in.ProfileVersion, in.Path, in.Digest, nullString(in.TeamSnapshotDigest), FormatTime(nowUTC()), instance.DefinitionID); e != nil {
			return e
		}
		var definitionID int64
		if e = tx.QueryRowContext(ctx, `SELECT n.id FROM graph_definitions n JOIN graph_definitions o ON o.mode=n.mode WHERE o.id=? AND n.team=? AND n.digest=?`, instance.DefinitionID, in.Team, in.Digest).Scan(&definitionID); e != nil {
			return e
		}
		if e = tx.QueryRowContext(ctx, `INSERT INTO research_launch_definitions(session_id,trigger_id,instance_id,content_digest,topology_digest,files,provenance,files_digest) VALUES(?,?,?,?,?,?,?,?) RETURNING id`, in.SessionID, in.TriggerID, instance.ID, in.ContentDigest, in.TopologyDigest, in.Files, metadata, captureBytesDigest(in.Files)).Scan(&launchID); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE graph_instances SET definition_id=?,current_node=? WHERE id=?`, definitionID, in.Node, instance.ID); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE graph_dispatches SET launch_id=?,node=? WHERE id=?`, launchID, in.Node, dispatch.ID); e != nil {
			return e
		}
		if in.Node != instance.CurrentNode {
			_, e = recordGraphTransitionTx(ctx, tx, GraphTransition{InstanceID: instance.ID, FromNode: instance.CurrentNode, ToNode: in.Node, OnOutcome: "graph_updated", At: nowUTC()})
		}
		return e
	})
	if err != nil {
		return 0, fmt.Errorf("store: repin graph dispatch: %w", err)
	}
	return launchID, nil
}
