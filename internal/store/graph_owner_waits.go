package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cloudvane/litefactory/internal/commandtext"
	"strings"
	"time"
)

// ErrGraphOwnerWait prevents dispatch while an owner question has no admitted reply.
var ErrGraphOwnerWait = errors.New("store: graph awaits an authorized owner reply")

// ErrGraphReplyInput refuses an authenticated owner reply whose content cannot
// be used (empty, too large, a discussion summary, no question to answer). It
// is a plain input error, not a broken invariant: the caller answers it once.
var ErrGraphReplyInput = errors.New("store: owner reply is not usable")

// ErrGraphReplyNotResumable refuses a claimed owner reply whose continuation
// is not the step the wait rests on, or needs an agent run it does not have.
// It is permanent for that reply: the caller releases the claim, tells the
// owner once and consumes the comment instead of holding admission forever.
// It also matches ErrGraphInvariant.
var ErrGraphReplyNotResumable = errors.New("store: owner reply cannot resume the waiting step")

// GraphOwnerWait retains a reply until its continuation attempt is allocated.
// Publication is read from the original report journal, never inferred from state.
type GraphOwnerWait struct {
	DeliveryKey                 string
	InstanceID, SourceAttemptID int64
	State, ReplySource          string
	OriginNode                  string
	AllowRunless                bool
	ReplyID                     int64
	ReplyToCommentID            int64
	ReplyBody                   string
	ReplyAuthorID               int64
	ClaimedAt                   time.Time
	ContinuationAttemptID       int64
	AllowanceAttemptID          int64
}

const graphWaitColumns = `delivery_key,instance_id,COALESCE(source_attempt_id,0),state,COALESCE(reply_id,0),COALESCE(reply_body,''),COALESCE(reply_author_id,0),claimed_at,COALESCE(continuation_attempt_id,0),COALESCE(origin_node,''),allow_runless,COALESCE(allowance_attempt_id,0),reply_source,reply_to_comment_id`

func scanGraphOwnerWait(row scanner) (GraphOwnerWait, error) {
	var out GraphOwnerWait
	var at sql.NullString
	err := row.Scan(&out.DeliveryKey, &out.InstanceID, &out.SourceAttemptID, &out.State, &out.ReplyID, &out.ReplyBody, &out.ReplyAuthorID, &at, &out.ContinuationAttemptID, &out.OriginNode, &out.AllowRunless, &out.AllowanceAttemptID, &out.ReplySource, &out.ReplyToCommentID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.ClaimedAt, err = scanTime(at)
	return out, err
}

// GetGraphOwnerWait reads the latest durable question and reply state for an instance.
func (db *DB) GetGraphOwnerWait(ctx context.Context, instanceID int64) (GraphOwnerWait, error) {
	return scanGraphOwnerWait(db.sql.QueryRowContext(ctx, `SELECT `+graphWaitColumns+` FROM graph_owner_waits WHERE instance_id=? ORDER BY rowid DESC LIMIT 1`, instanceID))
}

// GraphOwnerReply is constructed by authenticated daemon admission, not agent output.
// OwnerID is the configured numeric identity, SourceRef the observed issue source.
type GraphOwnerReply struct {
	InstanceID, OwnerID, AuthorID, CommentID, QuestionCommentID int64
	ReplyToCommentID                                            int64
	TaskRef, SourceRef, Mode, Workflow, DeliveryKey, Body       string
	At                                                          time.Time
}

// ClaimGraphOwnerReply authenticates and durably reserves an explicit reply once.
// It neither starts a process nor consumes the claim: allocation does that in the
// same transaction as StartGraphNodeAttempt. Replayed events are refused.
func (db *DB) ClaimGraphOwnerReply(ctx context.Context, in GraphOwnerReply) (out GraphOwnerWait, err error) {
	return db.claimGraphOwnerReply(ctx, in, false)
}

func (db *DB) claimGraphOwnerReply(ctx context.Context, in GraphOwnerReply, chat bool) (out GraphOwnerWait, err error) {
	// Owner authentication: only the configured owner, on this task's source.
	if in.OwnerID < 1 || in.AuthorID != in.OwnerID || in.CommentID < 1 || in.TaskRef == "" || in.SourceRef != in.TaskRef || in.DeliveryKey == "" || in.At.IsZero() {
		return out, graphInvariant("invalid authenticated graph reply")
	}
	switch {
	case commandtext.DiscussionSummary(in.Body):
		return out, fmt.Errorf("%w: a discussion summary is not an answer", ErrGraphReplyInput)
	case strings.TrimSpace(in.Body) == "":
		return out, fmt.Errorf("%w: the comment is empty", ErrGraphReplyInput)
	case len(in.Body) > 65536:
		return out, fmt.Errorf("%w: the comment is longer than 64 KiB", ErrGraphReplyInput)
	case in.ReplyToCommentID < 0, (in.QuestionCommentID < 1 && in.Workflow != "bug"), (strings.TrimSpace(in.Mode) == "" && in.Workflow != "bug"):
		return out, fmt.Errorf("%w: there is no open question for it to answer", ErrGraphReplyInput)
	}
	if chat {
		if in.Mode != "research" || in.Workflow != "research" || !IsChatTrigger(in.CommentID) {
			return out, graphInvariant("chat may answer only Research questions")
		}
	} else if IsFactoryTrigger(in.CommentID) {
		return out, graphInvariant("forge reply cannot use a private identity")
	}
	err = db.withTx(ctx, func(tx *sql.Tx) error {
		out, err = claimGraphOwnerReplyTx(ctx, tx, in, chat)
		return err
	})
	if err != nil {
		return out, fmt.Errorf("store: claim graph reply: %w", err)
	}
	return out, nil
}

func claimGraphOwnerReplyTx(ctx context.Context, tx *sql.Tx, in GraphOwnerReply, chat bool) (out GraphOwnerWait, err error) {
	if chat {
		if err := ownerActionEffectContextTx(ctx, tx); err != nil {
			return out, err
		}
	}
	wait, e := scanGraphOwnerWait(tx.QueryRowContext(ctx, `SELECT `+graphWaitColumns+` FROM graph_owner_waits WHERE delivery_key=? AND instance_id=?`, in.DeliveryKey, in.InstanceID))
	if e != nil {
		return out, e
	}
	if wait.State != "waiting" {
		return out, ErrGraphOwnerWait
	}
	var task, mode, workflow, status, node string
	var question int64
	var completed bool
	e = tx.QueryRowContext(ctx, `SELECT s.task_ref,CASE WHEN d.workflow='bug' THEN '' ELSE d.mode END,COALESCE(NULLIF(d.workflow,''),d.mode),i.status,COALESCE(w.origin_node,a.node),COALESCE(r.comment_id,0),COALESCE(r.completed,0) FROM graph_instances i JOIN sessions s ON s.id=i.session_id JOIN graph_definitions d ON d.id=i.definition_id JOIN graph_owner_waits w ON w.instance_id=i.id AND w.delivery_key=? LEFT JOIN graph_node_attempts a ON a.id=w.source_attempt_id LEFT JOIN report_deliveries r ON r.delivery_key=w.delivery_key WHERE i.id=?`, wait.DeliveryKey, in.InstanceID).Scan(&task, &mode, &workflow, &status, &node, &question, &completed)
	if e != nil {
		return out, e
	}
	replyWorkflow := in.Workflow
	if replyWorkflow == "" {
		replyWorkflow = in.Mode
	}
	ownerStop, e := validateOwnerStopReplyTx(ctx, tx, wait, in)
	if e != nil {
		return out, e
	}
	if task != in.TaskRef || mode != in.Mode || workflow != replyWorkflow || status != GraphRunning {
		return out, graphInvariant("reply does not match published active graph question")
	}
	// The open question is still owed its publication: the reply waits for it
	// like a comment written while the workflow is busy, and answers it once
	// publication recovery has posted it (#1514).
	// Chat answers only a question it displayed, so it keeps the invariant.
	if !ownerStop && (!completed || question < 1) {
		if chat {
			return out, graphInvariant("reply does not match published active graph question")
		}
		return out, fmt.Errorf("%w: its open question has not been posted yet", ErrGraphOwnerWait)
	}
	if !ownerStop && question != in.QuestionCommentID {
		return out, graphInvariant("reply does not match published active graph question")
	}
	var running int
	if e = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_node_attempts WHERE instance_id=? AND status='running'`, in.InstanceID).Scan(&running); e != nil {
		return out, e
	}
	if running != 0 {
		return out, ErrGraphAttemptRunning
	}
	if chat {
		var ordinal int64
		if e = tx.QueryRowContext(ctx, `SELECT rowid FROM graph_owner_waits WHERE delivery_key=?`, wait.DeliveryKey).Scan(&ordinal); e != nil {
			return out, e
		}
		in.CommentID = chatTriggerBase + ordinal
		if !IsChatTrigger(in.CommentID) {
			return out, graphInvariant("chat reply identity exhausted")
		}
		if e = validateChatResearchWaitTx(ctx, tx, wait); e != nil {
			return out, e
		}
	}
	source := "forge"
	if chat {
		source = "chat"
	}
	_, e = tx.ExecContext(ctx, `UPDATE graph_owner_waits SET state='claimed',reply_id=?,reply_body=?,reply_author_id=?,claimed_at=?,reply_source=?,reply_to_comment_id=? WHERE delivery_key=?`, in.CommentID, in.Body, in.AuthorID, FormatTime(in.At), source, in.ReplyToCommentID, in.DeliveryKey)
	if e != nil {
		return out, e
	}
	if e = setGraphInstanceTx(ctx, tx, in.InstanceID, node, GraphRunning, in.At, time.Time{}); e != nil {
		return out, e
	}
	if chat {
		if e = parkChatResearchReplyTx(ctx, tx, wait.InstanceID, node, in.At); e != nil {
			return out, e
		}
	}
	out, e = scanGraphOwnerWait(tx.QueryRowContext(ctx, `SELECT `+graphWaitColumns+` FROM graph_owner_waits WHERE delivery_key=?`, in.DeliveryKey))
	return out, e
}

func graphReplyAllocationTx(ctx context.Context, tx *sql.Tx, in GraphAttemptStart, attemptID int64) error {
	wait, err := scanGraphOwnerWait(tx.QueryRowContext(ctx, `SELECT `+graphWaitColumns+` FROM graph_owner_waits WHERE instance_id=? AND state IN ('waiting','claimed')`, in.InstanceID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if wait.State != "claimed" {
		return ErrGraphOwnerWait
	}
	origin := wait.OriginNode
	if origin == "" {
		if err = tx.QueryRowContext(ctx, `SELECT node FROM graph_node_attempts WHERE id=?`, wait.SourceAttemptID).Scan(&origin); err != nil {
			return err
		}
	}
	// Older Validate waits retained the preceding agent run as if the resolver
	// itself needed an agent. Recover only an ordinary resolver question.
	if in.RunID < 1 && !wait.AllowRunless && wait.OriginNode == "" {
		wait.AllowRunless, err = validateResolverQuestionTx(ctx, tx, wait.DeliveryKey, wait.InstanceID, wait.SourceAttemptID)
		if err != nil {
			return err
		}
	}
	// An Implement owner question rests on the coordinator's base sync, a
	// factory step. When that sync last ran right after the resolver agent, in
	// the resolver's run, the wait inherited that run and so looked agent-bound.
	// Resuming the same factory step needs no run (#1169).
	if in.RunID < 1 && !wait.AllowRunless && in.FactoryStep && in.Node == origin {
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM graph_instances i JOIN graph_definitions d ON d.id=i.definition_id WHERE i.id=? AND COALESCE(NULLIF(d.workflow,''),d.mode)='implement')`, in.InstanceID).Scan(&wait.AllowRunless); err != nil {
			return err
		}
	}
	if in.Node != origin || (in.RunID < 1 && !wait.AllowRunless) {
		return fmt.Errorf("%w: %w: reply allocation must resume the admitted origin and execution kind", ErrGraphInvariant, ErrGraphReplyNotResumable)
	}
	_, err = tx.ExecContext(ctx, `UPDATE graph_owner_waits SET state='allocated',continuation_attempt_id=? WHERE delivery_key=?`, attemptID, wait.DeliveryKey)
	return err
}

// validateOwnerStopReplyTx recognizes only retained factory stop data bound to
// this attempt's settled run. Ordinary graph questions keep publication checks.
func validateOwnerStopReplyTx(ctx context.Context, tx *sql.Tx, wait GraphOwnerWait, in GraphOwnerReply) (bool, error) {
	if in.Workflow != "bug" || wait.SourceAttemptID == 0 {
		return false, nil
	}
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT candidate FROM graph_comment_intents WHERE delivery_key=? AND instance_id=? AND source_attempt_id=?`, wait.DeliveryKey, wait.InstanceID, wait.SourceAttemptID).Scan(&raw); err != nil {
		return false, err
	}
	var candidate struct {
		OwnerStop *OwnerStop `json:"owner_stop"`
	}
	if err := json.Unmarshal(raw, &candidate); err != nil {
		return false, err
	}
	if candidate.OwnerStop == nil {
		return false, nil
	}
	var runID int64
	if err := tx.QueryRowContext(ctx, `SELECT run_id FROM graph_node_attempts WHERE id=? AND instance_id=? AND node=? AND status<>'running'`, wait.SourceAttemptID, wait.InstanceID, wait.OriginNode).Scan(&runID); err != nil {
		return false, err
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs WHERE id=?`, runID))
	if err != nil {
		return false, err
	}
	stop, ok := run.OwnerStop()
	if !ok || stop != *candidate.OwnerStop || run.FinishedAt.IsZero() {
		return false, graphInvariant("owner stop source has not settled")
	}
	var author int64
	var classification string
	if err := tx.QueryRowContext(ctx, `SELECT author_user_id,classification FROM comments WHERE session_id=? AND forge_comment_id=?`, run.SessionID, in.CommentID).Scan(&author, &classification); err != nil {
		return false, err
	}
	// The body may be a batch of several owner comments ending with this one,
	// so only the source's author is bound here.
	if author != in.OwnerID || classification != string(ClassificationInstruction) {
		return false, graphInvariant("owner stop reply source mismatch")
	}
	if stop.CommandID != 0 {
		var task, state string
		if err := tx.QueryRowContext(ctx, `SELECT task_ref,state FROM doctor_inbox WHERE id=? AND operation='stop'`, stop.CommandID).Scan(&task, &state); err != nil {
			return false, err
		}
		if task != in.TaskRef || state != "completed" {
			return false, graphInvariant("owner stop command has not completed")
		}
		var total, pending int
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(CASE WHEN completed=0 OR comment_id IS NULL THEN 1 ELSE 0 END),0) FROM report_deliveries WHERE doctor_command_id=?`, stop.CommandID).Scan(&total, &pending); err != nil {
			return false, err
		}
		if total == 0 || pending != 0 {
			return false, graphInvariant("owner stop acknowledgment remains owed")
		}
	}
	return true, nil
}

// validateResolverQuestionTx recognizes the factory resolver by its retained
// Validate instance, succeeded source and ordinary owner-question provenance.
// Its run ID is attribution to an earlier agent, not an execution requirement.
func validateResolverQuestionTx(ctx context.Context, tx *sql.Tx, key string, instanceID, sourceID int64) (bool, error) {
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM graph_comment_intents c JOIN graph_instances i ON i.id=c.instance_id JOIN graph_definitions d ON d.id=i.definition_id JOIN graph_node_attempts a ON a.id=c.source_attempt_id AND a.instance_id=i.id WHERE c.delivery_key=? AND c.instance_id=? AND c.source_attempt_id=? AND COALESCE(NULLIF(d.workflow,''),d.mode)='validate' AND c.kind='question' AND c.node='owner_ask' AND COALESCE(c.stop_origin,'')='' AND a.node='owner_resolve' AND a.status='succeeded')`, key, instanceID, sourceID).Scan(&allowed)
	return allowed, err
}

// ReleaseGraphOwnerReply returns a claimed reply that can never be allocated
// to the open wait, so the question waits for a new reply. It reports the node
// the wait rests on. A wait not claimed by replyID is ErrNotFound.
func (db *DB) ReleaseGraphOwnerReply(ctx context.Context, instanceID, replyID int64) (origin string, err error) {
	err = db.withTx(ctx, func(tx *sql.Tx) error {
		wait, e := scanGraphOwnerWait(tx.QueryRowContext(ctx, `SELECT `+graphWaitColumns+` FROM graph_owner_waits WHERE instance_id=? AND state='claimed' AND reply_id=?`, instanceID, replyID))
		if e != nil {
			return e
		}
		origin = wait.OriginNode
		if origin == "" {
			if e = tx.QueryRowContext(ctx, `SELECT node FROM graph_node_attempts WHERE id=?`, wait.SourceAttemptID).Scan(&origin); e != nil {
				return e
			}
		}
		if _, e = tx.ExecContext(ctx, `UPDATE graph_owner_waits SET state='waiting',reply_id=NULL,reply_body=NULL,reply_author_id=NULL,claimed_at=NULL,reply_source='forge',reply_to_comment_id=0 WHERE delivery_key=?`, wait.DeliveryKey); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `UPDATE graph_instances SET next_due_at=NULL WHERE id=?`, instanceID)
		return e
	})
	if err != nil {
		return "", fmt.Errorf("store: release graph reply: %w", err)
	}
	return origin, nil
}

// GraphReplyAdmissionState summarises, for a session's running graph
// instances, everything owner reply admission depends on: the instance's node,
// its open wait and that wait's reply, the question's publication and the
// number of running attempts. An owner comment queued behind a busy workflow
// cannot become admissible while this value stays the same (#1550).
func (db *DB) GraphReplyAdmissionState(ctx context.Context, sessionID int64) (string, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT i.id,i.current_node,COALESCE(w.delivery_key,''),COALESCE(w.state,''),COALESCE(w.reply_id,0),COALESCE(r.comment_id,0),COALESCE(r.completed,0),
(SELECT COUNT(*) FROM graph_node_attempts a WHERE a.instance_id=i.id AND a.status='running')
FROM graph_instances i LEFT JOIN graph_owner_waits w ON w.instance_id=i.id AND w.state IN ('waiting','claimed')
LEFT JOIN report_deliveries r ON r.delivery_key=w.delivery_key
WHERE i.session_id=? AND i.status='running' ORDER BY i.id,w.delivery_key`, sessionID)
	if err != nil {
		return "", fmt.Errorf("store: graph reply admission state of session %d: %w", sessionID, err)
	}
	defer rows.Close()
	var state strings.Builder
	for rows.Next() {
		var id, replyID, commentID, running int64
		var node, key, waitState string
		var completed bool
		if err := rows.Scan(&id, &node, &key, &waitState, &replyID, &commentID, &completed, &running); err != nil {
			return "", fmt.Errorf("store: graph reply admission state of session %d: %w", sessionID, err)
		}
		fmt.Fprintf(&state, "%d|%s|%s|%s|%d|%d|%t|%d;", id, node, key, waitState, replyID, commentID, completed, running)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("store: graph reply admission state of session %d: %w", sessionID, err)
	}
	return state.String(), nil
}
