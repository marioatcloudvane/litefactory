package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/store"
)

// ValidateResolveActivity applies the owner's reply. It runs no remote effect.
// It checks who wrote the reply and what it asks, records a check or the
// owner's confirmation of one effect, and returns one outcome:
//
//	wait       nothing to act on (no reply yet, a refused command, or a
//	           recorded check)
//	push       the owner confirmed push (or ship, while push is undone)
//	merge      the owner confirmed merge (or ship, after push)
//	close      the owner confirmed close (or ship, after merge)
//	stale      the branch head moved away from the tested commit
//	implement  the owner sent the work back to Implement
//
// A command never names a report revision: it applies to the run waiting now.
// Push and merge come back here; only while the reply is a ship does a pass
// without a new owner comment carry on to the next step.
//
// A refused command changes nothing but the notice shown to the owner.
type ValidateResolveActivity struct{ b ValidateFlowBindings }

// validateCommandHelp is the short list of what the owner can reply.
const validateCommandHelp = "Reply `ship` to push, merge and close; `" + ValidateImplementCommand + " <what to change>` to send it back to Implement; or `" + ValidateCheckCommand + " <criterion> pass|fail` to record your own check."

// Execute resolves one entry of the step.
func (h ValidateResolveActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	step, err := loadValidateStep(ctx, opts, req, h.b.Profile, graphexec.ValidateResolveAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	implements := slices.Contains(step.node.Outcomes, "implement")
	if !h.b.Delivery.ready() {
		return ActivityResult{Diagnostic: "validate owner steps lack delivery bindings"}, errors.New("validate owner steps lack delivery bindings")
	}
	st, err := LoadValidateState(ctx, opts, h.b.Profile, req.InstanceID)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	wait, err := opts.DB.GetGraphOwnerWait(ctx, req.InstanceID)
	if errors.Is(err, store.ErrNotFound) {
		// The first pass after the outcome.
		return validateResolveResult("wait", "no owner reply", st)
	}
	if err != nil {
		return ActivityResult{}, err
	}
	now := h.b.now(opts)
	refuse := func(outcome, why string) (ActivityResult, error) {
		if err := saveValidateNotice(ctx, opts, req.InstanceID, st.Revision, why, now); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return validateResolveResult(outcome, why, st)
	}
	if wait.State != "allocated" || wait.ContinuationAttemptID != req.NodeAttemptID {
		// A pass with no reply of its own. Only a ship that an earlier pass of
		// this step accepted carries on to the next delivery step.
		reentered, err := validateShipReentry(ctx, opts, req, wait)
		if err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		if !reentered {
			return validateResolveResult("wait", "no owner reply", st)
		}
		return h.continueShip(ctx, opts, req, st, wait, now, refuse)
	}
	if err := h.checkOwner(ctx, opts, wait); err != nil {
		if errors.Is(err, errValidateNotOwner) {
			return refuse("wait", validateNotOwnerText)
		}
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	// A reply this run already acted on (a restart replays the step) goes to the
	// same step again. Every step recovers on its own, so nothing is done twice.
	if outcome, ok := replayedValidateReply(ctx, opts, st, wait.ReplyID); ok {
		if isValidateShipReply(wait.ReplyBody) {
			return h.continueShip(ctx, opts, req, st, wait, now, refuse)
		}
		return validateResolveResult(outcome, "replayed", st)
	}
	if isValidateDiscussion(wait.ReplyBody) && !IsValidateShipWord(wait.ReplyBody) && slices.Contains(step.node.Outcomes, "answer") {
		// A plain comment is a question: the answer step answers it and
		// nothing is recorded or permitted.
		return h.accept(ctx, opts, req, now, "answer", "owner comment")
	}
	cmd, err := ParseValidateCommand(wait.ReplyBody)
	if err != nil {
		return refuse("wait", "That reply changed nothing: "+err.Error()+". "+validateCommandHelp)
	}
	headMatches := func() (ActivityResult, bool, error) {
		head, err := h.b.Delivery.Head(ctx)
		if err != nil {
			r, e := ActivityResult{Diagnostic: err.Error()}, fmt.Errorf("read the branch head: %w", err)
			return r, false, e
		}
		if head != st.Commit {
			r, e := refuse("stale", validateStaleText(head, st.Commit))
			return r, false, e
		}
		return ActivityResult{}, true, nil
	}
	switch cmd.Name {
	case ValidateCheckCommand:
		f, ok := st.finding(cmd.Criterion)
		if !ok || !f.Criterion {
			return refuse("wait", fmt.Sprintf("`%s` is not an acceptance criterion of this report. Use the criterion as the report names it.", cmd.Criterion))
		}
		if _, err := opts.DB.PutValidateVerdict(ctx, store.ValidateVerdict{InstanceID: req.InstanceID, Commit: st.Commit, Criterion: f.ID, Verdict: cmd.Verdict, Evidence: cmd.Evidence, CommentID: wait.ReplyID, AuthorID: wait.ReplyAuthorID, CreatedAt: now}); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return h.accept(ctx, opts, req, now, "wait", "check recorded")
	case ValidateImplementCommand, ValidateReturnCommand:
		switch {
		case !implements:
			return refuse("wait", "This Validate run has no step that hands work back to Implement.")
		case st.Reimplementing:
			return refuse("wait", fmt.Sprintf("Commit `%s` was already sent back to Implement.", report.ShortCommit(st.Commit)))
		case !st.Assessed || len(st.Stories) == 0:
			return refuse("wait", "The review of this commit is not recorded yet, so there is nothing to send back.")
		case len(st.implementTargets()) == 0 && strings.TrimSpace(cmd.Guidance) == "":
			return refuse("wait", "Nothing failed, so Implement has nothing to fix. Say what to change: `"+ValidateImplementCommand+" <what to change>`.")
		}
		return h.accept(ctx, opts, req, now, "implement", "implement confirmed")
	case ValidatePushCommand:
		if r, ok, err := headMatches(); !ok {
			return r, err
		}
		switch {
		case !st.Assessed:
			return refuse("wait", "Push waits until the review of this commit is recorded.")
		case effectDone(st.Effects.Push) && effectDone(st.Effects.PR):
			return refuse("wait", "The tested commit is already pushed and its pull request exists.")
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectPush, st.Commit); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		if st.Effects.PR != nil && !effectDone(st.Effects.PR) {
			if err := h.begin(ctx, opts, req, st, wait, now, store.EffectPR, st.Commit); err != nil {
				return ActivityResult{Diagnostic: err.Error()}, err
			}
		}
		return h.accept(ctx, opts, req, now, "push", "push confirmed")
	case ValidateMergeCommand:
		if r, ok, err := headMatches(); !ok {
			return r, err
		}
		pr := decodeEffectResult(st.Effects.PR)
		switch {
		case !effectDone(st.Effects.Push) || !effectDone(st.Effects.PR) || pr.Number < 1:
			return refuse("wait", "Merge is refused: the tested commit is not pushed yet. Reply `ship` to do both.")
		case effectDone(st.Effects.Merge):
			return refuse("wait", "The pull request is already merged.")
		case pr.Head != st.Commit:
			return refuse("wait", fmt.Sprintf("Merge is refused: pull request #%d is at `%s`, not at the tested commit `%s`.", pr.Number, report.ShortCommit(pr.Head), report.ShortCommit(st.Commit)))
		case cmd.PR != 0 && (cmd.PR != pr.Number || cmd.Head != pr.Head):
			return refuse("wait", fmt.Sprintf("Merge is refused: the pull request is #%d at `%s`; the command named #%d at `%s`.", pr.Number, report.ShortCommit(pr.Head), cmd.PR, report.ShortCommit(cmd.Head)))
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectMerge, fmt.Sprintf("%d@%s", pr.Number, pr.Head)); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return h.accept(ctx, opts, req, now, "merge", "merge confirmed")
	case ValidateCloseCommand:
		target, err := h.b.Delivery.Target(ctx, opts, req)
		if err != nil {
			return ActivityResult{Diagnostic: err.Error()}, fmt.Errorf("resolve the issues to close: %w", err)
		}
		set := target.CloseSet()
		listed := slices.Clone(cmd.Issues)
		slices.Sort(listed)
		switch {
		case !effectDone(st.Effects.Merge):
			return refuse("wait", "Close is refused: the pull request is not merged yet.")
		case effectDone(st.Effects.Close):
			return refuse("wait", "The issues are already closed.")
		case len(listed) > 0 && !slices.Equal(listed, set):
			return refuse("wait", fmt.Sprintf("Close closes exactly these issues: %s.", validateNumbers(set)))
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectClose, validateNumbers(set)); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return h.accept(ctx, opts, req, now, "close", "close confirmed")
	case ValidateShipCommand:
		if opts.ProjectApprovers && validateShipSettlesTicketDecisions(st) {
			approver, err := ticketOwnerID(ctx, opts)
			if err != nil || wait.ReplyAuthorID != approver {
				return refuse("wait", "The project ticket approver must settle the open acceptance checks before the code owner can ship.")
			}
		}
		if !st.Assessed {
			return refuse("wait", "Ship waits until the review of this commit is recorded.")
		}
		if effectDone(st.Effects.Close) {
			return refuse("wait", "Delivery is already complete.")
		}
		if r, ok, err := headMatches(); !ok {
			return r, err
		}
		return h.shipStep(ctx, opts, req, st, wait, now)
	}
	return refuse("wait", "That reply changed nothing. "+validateCommandHelp)
}

// errValidateNotOwner marks a reply from someone who may not decide.
var errValidateNotOwner = errors.New("the reply is not the owner's")

// validateNotOwnerText is the notice a reply from someone else gets.
const validateNotOwnerText = "Only the owner can give Validate commands; this reply changed nothing."

// checkOwner verifies the reply's author is the owner who may give it. With
// separate project approvers the code approver delivers and the ticket
// approver checks.
func (h ValidateResolveActivity) checkOwner(ctx context.Context, opts Options, wait store.GraphOwnerWait) error {
	owner, err := h.b.Delivery.OwnerID(ctx, opts)
	if opts.ProjectApprovers && !isValidateCodeControlBody(wait.ReplyBody) {
		owner, err = ticketOwnerID(ctx, opts)
	} else if alt, ok := ticketCodeOwnerID(ctx, opts); ok && wait.ReplyAuthorID == alt {
		owner, err = alt, nil
	}
	if err != nil || owner < 1 {
		return errors.Join(errors.New("the owner identity cannot be resolved"), err)
	}
	if wait.ReplyAuthorID != owner {
		return errValidateNotOwner
	}
	return nil
}

// validateStaleText explains a branch that moved after the test.
func validateStaleText(head, tested string) string {
	return fmt.Sprintf("The branch is now at `%s`, but Validate tested `%s`. Only the tested commit can be delivered. Comment `%s` to test the new head. Nothing was pushed or merged.", report.ShortCommit(head), report.ShortCommit(tested), ValidateStartCommand)
}

// validateShipReentry says this pass re-enters the step on a ship reply an
// earlier, finished pass of the same step in this run accepted: the wait is
// still allocated to that pass and no new owner comment arrived.
func validateShipReentry(ctx context.Context, opts Options, req ActivityRequest, wait store.GraphOwnerWait) (bool, error) {
	if wait.State != "allocated" || wait.ContinuationAttemptID < 1 || wait.ContinuationAttemptID == req.NodeAttemptID {
		return false, nil
	}
	if !isValidateShipReply(wait.ReplyBody) {
		return false, nil
	}
	previous, err := opts.DB.GetGraphNodeAttempt(ctx, wait.ContinuationAttemptID)
	if err != nil {
		return false, err
	}
	current, err := opts.DB.GetGraphNodeAttempt(ctx, req.NodeAttemptID)
	if err != nil {
		return false, err
	}
	return previous.InstanceID == req.InstanceID && current.InstanceID == req.InstanceID && previous.Node == current.Node &&
		previous.Status == store.GraphSucceeded && current.ID > previous.ID, nil
}

// isValidateShipReply says the reply is a ship command.
func isValidateShipReply(body string) bool {
	cmd, err := ParseValidateCommand(body)
	return err == nil && cmd.Name == ValidateShipCommand
}

// continueShip carries an accepted ship on to the next delivery step. The owner
// and the branch head are checked again.
func (h ValidateResolveActivity) continueShip(ctx context.Context, opts Options, req ActivityRequest, st ValidateState, wait store.GraphOwnerWait, now time.Time, refuse func(outcome, why string) (ActivityResult, error)) (ActivityResult, error) {
	if err := h.checkOwner(ctx, opts, wait); err != nil {
		if errors.Is(err, errValidateNotOwner) {
			return refuse("wait", validateNotOwnerText)
		}
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	head, err := h.b.Delivery.Head(ctx)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, fmt.Errorf("read the branch head: %w", err)
	}
	if head != st.Commit && !effectDone(st.Effects.Merge) {
		return refuse("stale", validateStaleText(head, st.Commit))
	}
	return h.shipStep(ctx, opts, req, st, wait, now)
}

// shipStep records the intent of the first undone delivery step of a ship
// reply and returns it: push with the pull request, then merge at the recorded
// pull request number and head, then close of the issues. Each intent carries
// the ship reply as its confirmation, so a later ship re-arms a failed or
// uncertain step and finished steps are never repeated. A step this reply
// already tried and that failed stops the ship.
func (h ValidateResolveActivity) shipStep(ctx context.Context, opts Options, req ActivityRequest, st ValidateState, wait store.GraphOwnerWait, now time.Time) (ActivityResult, error) {
	stop := func(why string) (ActivityResult, error) {
		if err := saveValidateNotice(ctx, opts, req.InstanceID, st.Revision, why, now); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return validateResolveResult("wait", why, st)
	}
	tried := func(e *store.ValidateEffect) bool {
		return e != nil && e.ConfirmCommentID == wait.ReplyID && (e.State == store.EffectFailed || e.State == store.EffectUncertain)
	}
	const retry = " Reply `ship` again to retry from this step."
	switch {
	case !effectDone(st.Effects.Push) || !effectDone(st.Effects.PR):
		if tried(st.Effects.Push) || tried(st.Effects.PR) {
			return stop("Ship stopped at push: " + effectFailure(st.Effects.Push, st.Effects.PR) + retry)
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectPush, st.Commit); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		if st.Effects.PR != nil && !effectDone(st.Effects.PR) {
			if err := h.begin(ctx, opts, req, st, wait, now, store.EffectPR, st.Commit); err != nil {
				return ActivityResult{Diagnostic: err.Error()}, err
			}
		}
		return h.accept(ctx, opts, req, now, "push", "ship: push")
	case !effectDone(st.Effects.Merge):
		pr := decodeEffectResult(st.Effects.PR)
		if pr.Number < 1 || pr.Head != st.Commit {
			return stop(fmt.Sprintf("Ship stopped at merge: pull request #%d is at `%s`, not at the tested commit `%s`.", pr.Number, report.ShortCommit(pr.Head), report.ShortCommit(st.Commit)))
		}
		if tried(st.Effects.Merge) && mergeConflicted(st.Effects.Merge) {
			return stop(fmt.Sprintf("Ship stopped at merge: pull request #%d conflicts with its target branch. Comment `%s`: Implement brings the target branch in and resolves the conflict; then comment `%s`.", pr.Number, ValidateSyncCommand, ValidateStartCommand))
		}
		if tried(st.Effects.Merge) {
			return stop("Ship stopped at merge: " + effectFailure(st.Effects.Merge) + retry)
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectMerge, fmt.Sprintf("%d@%s", pr.Number, pr.Head)); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return h.accept(ctx, opts, req, now, "merge", "ship: merge")
	case !effectDone(st.Effects.Close):
		if tried(st.Effects.Close) {
			return stop("Ship stopped at close: " + effectFailure(st.Effects.Close) + retry)
		}
		target, err := h.b.Delivery.Target(ctx, opts, req)
		if err != nil {
			return ActivityResult{Diagnostic: err.Error()}, fmt.Errorf("resolve the issues to close: %w", err)
		}
		if err := h.begin(ctx, opts, req, st, wait, now, store.EffectClose, validateNumbers(target.CloseSet())); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return h.accept(ctx, opts, req, now, "close", "ship: close")
	}
	return stop("Delivery is already complete.")
}

// begin records the intent of one owner-confirmed effect on the tested commit.
func (h ValidateResolveActivity) begin(ctx context.Context, opts Options, req ActivityRequest, st ValidateState, wait store.GraphOwnerWait, now time.Time, kind, target string) error {
	_, _, err := opts.DB.BeginValidateEffect(ctx, store.ValidateEffect{InstanceID: req.InstanceID, Kind: kind, Commit: st.Commit, Target: target, ConfirmCommentID: wait.ReplyID, CreatedAt: now})
	return err
}

// effectFailure is the recorded reason of the first failed or uncertain effect.
func effectFailure(effects ...*store.ValidateEffect) string {
	for _, e := range effects {
		if e != nil && e.State != store.EffectSucceeded && strings.TrimSpace(e.Error) != "" {
			return clipRunes(oneLine(e.Error), 300) + "."
		}
	}
	return "the step did not succeed."
}

// ValidateSyncCommand is the parent comment that sends the work to Implement,
// whose coordinator merges the target branch into the feature branch and
// resolves a conflict.
const ValidateSyncCommand = "/implement Bring the target branch into the feature branch and resolve the merge conflict."

// mergeConflicted reports a merge GitHub refused because the pull request
// conflicts with its target (405 "Pull Request has merge conflicts").
func mergeConflicted(e *store.ValidateEffect) bool {
	if e == nil || e.State != store.EffectFailed {
		return false
	}
	reason := strings.ToLower(e.Error)
	return strings.Contains(reason, "405") && strings.Contains(reason, "merge conflict")
}

// accept clears the notice and returns the outcome.
func (h ValidateResolveActivity) accept(ctx context.Context, opts Options, req ActivityRequest, now time.Time, outcome, what string) (ActivityResult, error) {
	after, err := LoadValidateState(ctx, opts, h.b.Profile, req.InstanceID)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if err := saveValidateNotice(ctx, opts, req.InstanceID, after.Revision, "", now); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	return validateResolveResult(outcome, what, after)
}

func validateResolveResult(outcome, what string, st ValidateState) (ActivityResult, error) {
	return validateJSONResult(outcome, map[string]any{"outcome": outcome, "detail": what, "commit": st.Commit, "revision": st.Revision, "green": st.Green})
}

func validateJSONResult(outcome string, v any) (ActivityResult, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return ActivityResult{}, err
	}
	return ActivityResult{Outcome: outcome, Kind: store.GraphOutputJSON, Output: raw}, nil
}

// replayedValidateReply finds what an owner reply already did: the delivery
// step its confirmation carries on, or wait when it only recorded a check.
func replayedValidateReply(ctx context.Context, opts Options, st ValidateState, commentID int64) (string, bool) {
	effects, err := opts.DB.ListValidateEffects(ctx, st.InstanceID)
	if err == nil {
		for _, e := range effects {
			if e.ConfirmCommentID != commentID || e.Commit != st.Commit {
				continue
			}
			switch e.Kind {
			case store.EffectPush, store.EffectPR:
				return "push", true
			case store.EffectMerge:
				return "merge", true
			case store.EffectClose:
				return "close", true
			}
		}
	}
	for _, f := range st.Findings {
		if f.Verdict != nil && f.Verdict.CommentID == commentID {
			return "wait", true
		}
	}
	return "", false
}

// isValidateDiscussion says an owner reply is a plain comment, not a command.
func isValidateDiscussion(body string) bool {
	c := ParseCommand(body)
	return c.Kind == KindFreeText && c.Name == "" && strings.TrimSpace(body) != "" && !strings.HasPrefix(strings.TrimSpace(body), "/")
}

// validateShipSettlesTicketDecisions says a criterion still waits for a check
// that, with separate project approvers, only the ticket approver may give.
func validateShipSettlesTicketDecisions(st ValidateState) bool {
	for _, f := range st.Findings {
		if f.Criterion && f.State != findingSatisfied && f.State != findingOwnerPassed {
			return true
		}
	}
	return false
}
