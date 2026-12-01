package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/commandtext"
	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
)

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
	// Only the two new short forms belong to this resolver. Preserve all
	// existing explicit commands and mixed feedback for their original policy.
	if len(fields) != 1 && (len(fields) != 2 || !strings.HasPrefix(fields[1], "d-")) {
		return body, nil
	}
	if b, e := db.GetOwnerDecisionBinding(ctx, task, comment); e == nil {
		if b.Body != body || b.AuthorID != author || b.ReplyToCommentID != publicationID {
			return body, errors.New("the admitted Plan decision changed on replay")
		}
		return withRest(b.Normalized), nil
	} else if !errors.Is(e, store.ErrNotFound) {
		return body, e
	}
	reference := ""
	if len(fields) == 2 {
		reference = fields[1]
	}
	var d store.OwnerDecisionDisplay
	var err error
	if key != "" && fields[0] == "/approve-plan" {
		d, err = db.ResolveOwnerStoryDecisionDisplay(ctx, task, fields[0], reference, publicationID, key)
	} else {
		d, err = db.ResolveOwnerDecisionDisplay(ctx, task, fields[0], reference, publicationID)
	}
	if err != nil {
		return body, err
	}
	if err = db.PutOwnerDecisionBinding(ctx, store.OwnerDecisionBinding{TaskRef: task, CommentID: comment, AuthorID: author, ReplyToCommentID: publicationID, Body: body, Normalized: d.Target, Display: d, CreatedAt: now}); err != nil {
		return body, err
	}
	return withRest(d.Target), nil
}
