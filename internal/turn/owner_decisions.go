package turn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/commandtext"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
)

// ResolveValidateDecision resolves shorthand once and retains the exact target
// separately from the immutable admitted owner text. Authentication belongs to
// the caller, before this method is invoked.
func ResolveValidateDecision(ctx context.Context, opts Options, req ActivityRequest, st ValidateState, wait store.GraphOwnerWait) (ValidateCommand, store.OwnerDecisionBinding, error) {
	instance, err := opts.DB.GetGraphInstance(ctx, req.InstanceID)
	if err != nil {
		return ValidateCommand{}, store.OwnerDecisionBinding{}, err
	}
	session, err := opts.DB.GetSession(ctx, instance.SessionID)
	if err != nil {
		return ValidateCommand{}, store.OwnerDecisionBinding{}, err
	}
	if saved, e := opts.DB.GetOwnerDecisionBinding(ctx, session.TaskRef, wait.ReplyID); e == nil {
		if saved.Body != wait.ReplyBody || saved.AuthorID != wait.ReplyAuthorID || saved.ReplyToCommentID != wait.ReplyToCommentID {
			return ValidateCommand{}, saved, errors.New("the admitted owner decision changed on replay")
		}
		c, e := ParseValidateCommand(saved.Normalized)
		return c, saved, e
	} else if !errors.Is(e, store.ErrNotFound) {
		return ValidateCommand{}, saved, e
	}
	cmd, err := ParseValidateCommand(wait.ReplyBody)
	if err != nil {
		return cmd, store.OwnerDecisionBinding{}, err
	}
	if cmd.Revision != "" {
		if cmd.Revision != st.Revision {
			return cmd, store.OwnerDecisionBinding{}, nil
		}
		// Explicit revisions remain compatible with retained legacy reports,
		// but supplied transport identity must still name that same display.
		var d store.OwnerDecisionDisplay
		var e error
		if wait.ReplyToCommentID > 0 {
			d, e = opts.DB.ResolveOwnerDecisionDisplay(ctx, session.TaskRef, cmd.Name, "", wait.ReplyToCommentID)
		} else {
			d, e = opts.DB.ExplicitOwnerDecisionDisplay(ctx, session.TaskRef, cmd.Name, cmd.Revision)
		}
		if errors.Is(e, store.ErrNotFound) && wait.ReplyToCommentID == 0 {
			return cmd, store.OwnerDecisionBinding{}, nil
		}
		if e != nil {
			return cmd, store.OwnerDecisionBinding{}, fmt.Errorf("%w. %s", e, validateCurrentGuidance(ctx, opts, req, st))
		}
		if d.InstanceID != req.InstanceID || d.Revision != cmd.Revision {
			return cmd, store.OwnerDecisionBinding{}, errors.New("the explicit report revision is stale. " + validateCurrentGuidance(ctx, opts, req, st))
		}
		b := store.OwnerDecisionBinding{TaskRef: session.TaskRef, CommentID: wait.ReplyID, AuthorID: wait.ReplyAuthorID, ReplyToCommentID: wait.ReplyToCommentID, Body: wait.ReplyBody, Normalized: wait.ReplyBody, Display: d, CreatedAt: wait.ClaimedAt}
		e = opts.DB.PutOwnerDecisionBinding(ctx, b)
		return cmd, b, e
	}
	d, err := opts.DB.ResolveOwnerDecisionDisplay(ctx, session.TaskRef, cmd.Name, cmd.Reference, wait.ReplyToCommentID)
	if err != nil {
		return cmd, store.OwnerDecisionBinding{}, fmt.Errorf("%w. %s", err, validateCurrentGuidance(ctx, opts, req, st))
	}
	if d.InstanceID != req.InstanceID || d.Revision != st.Revision {
		return cmd, store.OwnerDecisionBinding{}, errors.New("that displayed decision is stale. " + validateCurrentGuidance(ctx, opts, req, st))
	}
	head, tail := firstToken(strings.TrimSpace(commandtext.Normalize(wait.ReplyBody)))
	if cmd.Reference != "" {
		tail = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tail), cmd.Reference))
	}
	normalized := head + " " + d.Revision
	if strings.TrimSpace(tail) != "" {
		normalized += " " + strings.TrimSpace(tail)
	}
	b := store.OwnerDecisionBinding{TaskRef: session.TaskRef, CommentID: wait.ReplyID, AuthorID: wait.ReplyAuthorID, ReplyToCommentID: wait.ReplyToCommentID, Body: wait.ReplyBody, Normalized: normalized, Display: d, CreatedAt: wait.ClaimedAt}
	if err = opts.DB.PutOwnerDecisionBinding(ctx, b); err != nil {
		return cmd, b, err
	}
	cmd, err = ParseValidateCommand(normalized)
	return cmd, b, err
}

func validateDecisionTarget(st ValidateState) string {
	return fmt.Sprintf("validate:%d:%s:%s", st.InstanceID, st.Commit, st.DeliveryCommit)
}

// ResolvePlanDecision retains a shorthand approval's exact displayed command.
// Existing full commands continue through the established Plan checks.
func ResolvePlanDecision(ctx context.Context, db *store.DB, task string, comment, author int64, body string, now time.Time, replyTo ...int64) (string, error) {
	return ResolvePlanStoryDecision(ctx, db, task, comment, author, body, now, "", replyTo...)
}

// ResolvePlanStoryDecision scopes child shorthand while preserving exact refs.
func ResolvePlanStoryDecision(ctx context.Context, db *store.DB, task string, comment, author int64, body string, now time.Time, key string, replyTo ...int64) (string, error) {
	publicationID := int64(0)
	if len(replyTo) > 0 {
		publicationID = replyTo[0]
	}
	fields := strings.Fields(commandtext.Normalize(body))
	if len(fields) == 0 || (fields[0] != "/approve-plan" && fields[0] != "/approve-plan-set") {
		return body, nil
	}
	// A story approval is read from the first line; the lines below it are
	// guidance for the next stage and follow the resolved command.
	rest := ""
	if fields[0] == "/approve-plan" {
		var line string
		line, rest = planbrief.PlanCommandLine(body)
		fields = strings.Fields(line)
	}
	withRest := func(target string) string {
		if rest == "" {
			return target
		}
		return target + "\n" + rest
	}
	if b, e := db.GetOwnerDecisionBinding(ctx, task, comment); e == nil {
		if b.Body != body || b.AuthorID != author || b.ReplyToCommentID != publicationID {
			return body, errors.New("the admitted Plan decision changed on replay")
		}
		return withRest(b.Normalized), nil
	} else if !errors.Is(e, store.ErrNotFound) {
		return body, e
	}
	// The one review waiting now binds a command written without its exact
	// arguments when no display does: text after the command, a missing
	// display, or several displays for what is a single waiting review.
	bare := func(displayErr error) (string, error) {
		state, _, err := db.GetPlanWorkflowState(ctx, task)
		if err != nil || slices.Contains(state.ConsumedReplies, comment) {
			return body, errors.Join(err, displayErr)
		}
		expanded, err := state.ExpandBareApproval(body, key)
		if err == nil && expanded == body && displayErr != nil {
			return body, displayErr
		}
		return expanded, err
	}
	reference := ""
	switch {
	case len(fields) == 2 && strings.HasPrefix(fields[1], "d-"):
		reference = fields[1]
	case len(fields) != 1:
		return bare(nil)
	}
	var d store.OwnerDecisionDisplay
	var err error
	if key != "" && fields[0] == "/approve-plan" {
		d, err = db.ResolveOwnerStoryDecisionDisplay(ctx, task, fields[0], reference, publicationID, key)
	} else {
		d, err = db.ResolveOwnerDecisionDisplay(ctx, task, fields[0], reference, publicationID)
	}
	if err != nil {
		// An explicit short reference or reply-to never falls back.
		if reference == "" && publicationID == 0 {
			return bare(err)
		}
		return body, err
	}
	if err = db.PutOwnerDecisionBinding(ctx, store.OwnerDecisionBinding{TaskRef: task, CommentID: comment, AuthorID: author, ReplyToCommentID: publicationID, Body: body, Normalized: d.Target, Display: d, CreatedAt: now}); err != nil {
		return body, err
	}
	return withRest(d.Target), nil
}
