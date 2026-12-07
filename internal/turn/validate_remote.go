package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/store"
)

// The remote steps each do one owner-authorized effect. They act only on an
// effect the resolve step recorded as intent from the owner's own command; a run
// that reaches one without such an intent does nothing. Each checks the real
// remote state first, so a restart or a lost reply never repeats an effect. A
// failed or uncertain effect is recorded and shown; only the owner repeating the
// command retries it.

type validateRemote struct {
	b      ValidateFlowBindings
	opts   Options
	req    ActivityRequest
	st     ValidateState
	target ValidateDeliveryTarget
}

func (b ValidateFlowBindings) remote(ctx context.Context, opts Options, req ActivityRequest, action string) (*validateRemote, error) {
	if _, err := loadValidateStep(ctx, opts, req, b.Profile, action); err != nil {
		return nil, err
	}
	if !b.Delivery.ready() {
		return nil, errors.New("validate owner steps lack delivery bindings")
	}
	st, err := LoadValidateState(ctx, opts, b.Profile, req.InstanceID)
	if err != nil {
		return nil, err
	}
	target, err := b.Delivery.Target(ctx, opts, req)
	if err != nil {
		return nil, fmt.Errorf("resolve the delivery target: %w", err)
	}
	return &validateRemote{b: b, opts: opts, req: req, st: st, target: target}, nil
}

// settle records the end of an effect attempt. It never loses the reason.
func (r *validateRemote) settle(ctx context.Context, e store.ValidateEffect, state string, result any, reason string) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if (state == store.EffectFailed || state == store.EffectUncertain) && r.opts.Logger != nil {
		r.opts.Logger.Warn("validate effect did not succeed",
			"instance", r.req.InstanceID, "effect", e.Kind, "commit", r.st.Commit, "state", state, "reason", reason)
	}
	return r.opts.DB.SettleValidateEffect(ctx, e.ID, state, raw, reason, r.b.now(r.opts))
}

// headMatches re-checks the confirmed head before any remote action.
func (r *validateRemote) headMatches(ctx context.Context) (string, bool, error) {
	head, err := r.b.Delivery.Head(ctx)
	if err != nil {
		return "", false, fmt.Errorf("read the branch head: %w", err)
	}
	return head, head == r.st.Commit, nil
}

// intent returns the effect of a kind that waits to be carried out.
func (r *validateRemote) intent(ctx context.Context, kind, target string) (store.ValidateEffect, bool, error) {
	e, err := r.opts.DB.GetValidateEffect(ctx, r.req.InstanceID, kind, target)
	if errors.Is(err, store.ErrNotFound) {
		return e, false, nil
	}
	return e, err == nil && e.State == store.EffectIntent, err
}

// done ends a step that has no remote failure of its own to raise. A failure of
// recording the settlement itself is raised, because the record is the truth.
func done(payload map[string]any, errs ...error) (ActivityResult, error) {
	if err := errors.Join(errs...); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	return validateJSONResult("done", payload)
}

// ---- push -------------------------------------------------------------------

// ValidatePushActivity pushes the displayed delivery commit guarded by the expected remote
// head, then finds or creates the pull request into the base.
type ValidatePushActivity struct{ b ValidateFlowBindings }

// Execute pushes and opens the pull request, each only once.
func (h ValidatePushActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	return (DeliveryActivity{validate: &h.b, operation: "push"}).Execute(ctx, opts, req)
}

func (h ValidatePushActivity) execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	r, err := h.b.remote(ctx, opts, req, graphexec.ValidatePushAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	commit := r.st.Commit
	push, pushing, err := r.intent(ctx, store.EffectPush, commit)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	pr, opening, err := r.intent(ctx, store.EffectPR, commit)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if !pushing && !opening {
		return done(map[string]any{"acted": false})
	}
	if head, ok, err := r.headMatches(ctx); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	} else if !ok {
		why := fmt.Sprintf("The branch head moved to %s; the displayed delivery commit is %s. Nothing was pushed.", report.ShortCommit(head), report.ShortCommit(commit))
		for _, e := range []store.ValidateEffect{push, pr} {
			if e.State == store.EffectIntent {
				if err := r.settle(ctx, e, store.EffectFailed, map[string]any{}, why); err != nil {
					return ActivityResult{}, err
				}
			}
		}
		return done(map[string]any{"acted": false, "stale": true})
	}
	if pushing {
		if err := r.push(ctx, push); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		if push, err = r.opts.DB.GetValidateEffect(ctx, req.InstanceID, store.EffectPush, commit); err != nil {
			return ActivityResult{}, err
		}
	}
	if push.State != store.EffectSucceeded {
		return done(map[string]any{"acted": true, "push": push.State})
	}
	if !opening {
		// The owner confirmed push; the pull request is the second half of it.
		if pr.ID == 0 {
			if pr, _, err = r.opts.DB.BeginValidateEffect(ctx, store.ValidateEffect{InstanceID: req.InstanceID, Kind: store.EffectPR, Commit: commit, Target: commit, ConfirmCommentID: push.ConfirmCommentID, CreatedAt: r.b.now(opts)}); err != nil {
				return ActivityResult{Diagnostic: err.Error()}, err
			}
			opening = pr.State == store.EffectIntent
		}
	}
	if opening {
		if err := r.openPR(ctx, pr); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
	}
	return done(map[string]any{"acted": true})
}

// push publishes the delivery commit unless the remote branch already holds it.
func (r *validateRemote) push(ctx context.Context, e store.ValidateEffect) error {
	commit := r.st.Commit
	remote, err := r.b.Delivery.code().GetDeliveryHead(ctx, r.target.Repo, r.target.Branch)
	if err != nil {
		if !errors.Is(err, github.ErrNotFound) {
			return r.settle(ctx, e, store.EffectUncertain, map[string]any{}, "The remote branch head could not be read: "+err.Error())
		}
		remote = ""
	}
	if remote == commit {
		return r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Head: commit}, "")
	}
	// A pull request from the branch merged at the delivery commit already
	// delivered it (the merge may have deleted the remote branch): nothing to push.
	if prs, err := r.b.Delivery.code().ListDeliveryPRs(ctx, r.target.Repo, r.target.Branch); err == nil {
		for _, p := range prs {
			if p.Merged && p.Number > 0 && p.Branch == r.target.Branch && p.Target == r.target.Base && p.Head == commit {
				return r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Head: commit}, "")
			}
		}
	}
	pushErr := r.b.Delivery.Publish(ctx, commit, remote)
	after, readErr := r.b.Delivery.code().GetDeliveryHead(ctx, r.target.Repo, r.target.Branch)
	switch {
	case readErr == nil && after == commit:
		return r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Head: commit}, "")
	case pushErr != nil:
		return r.settle(ctx, e, store.EffectFailed, map[string]any{}, "Pushing the delivery commit failed: "+pushErr.Error())
	}
	return r.settle(ctx, e, store.EffectUncertain, map[string]any{}, "The push reported success but the remote branch does not hold the delivery commit yet.")
}

// openPR finds the pull request at the displayed delivery commit or creates it.
func (r *validateRemote) openPR(ctx context.Context, e store.ValidateEffect) error {
	commit := r.st.Commit
	find := func() (github.DeliveryPR, bool, error) {
		prs, err := r.b.Delivery.code().ListDeliveryPRs(ctx, r.target.Repo, r.target.Branch)
		if err != nil {
			return github.DeliveryPR{}, false, err
		}
		var open github.DeliveryPR
		for _, p := range prs {
			if p.Branch != r.target.Branch || p.Target != r.target.Base || p.Number < 1 {
				continue
			}
			if p.Merged && p.Head == commit {
				return p, true, nil
			}
			if p.State == "open" && open.Number == 0 {
				open = p
			}
		}
		return open, open.Number > 0, nil
	}
	pr, found, err := find()
	if err != nil {
		return r.settle(ctx, e, store.EffectUncertain, map[string]any{}, "The pull requests could not be listed: "+err.Error())
	}
	if !found {
		titleText := graphDeliveryTitle(fmt.Sprintf("Deliver issue %s", r.target.Parent.display().Label))
		title, err := r.b.Delivery.Redactor.Apply(ctx, titleText, 256)
		if err != nil {
			return r.settle(ctx, e, store.EffectFailed, map[string]any{}, err.Error())
		}
		authorization := fmt.Sprintf("Owner-authorized delivery of tested commit `%s` (tests: %s).\n\n", report.ShortCommit(commit), r.st.Suite.Outcome)
		body, err := r.b.Delivery.Redactor.Apply(ctx, fmt.Sprintf("%s\nIssue %s.\n\n<!-- lf:validate-pr run=%d -->", authorization, r.target.Parent.display().Reference(), r.req.InstanceID), 65536)
		if err != nil {
			return r.settle(ctx, e, store.EffectFailed, map[string]any{}, err.Error())
		}
		created, createErr := r.b.Delivery.code().CreateDeliveryPR(ctx, r.target.Repo, r.target.Branch, r.target.Base, title, body)
		if createErr != nil {
			// A lost reply may still have created it: look before saying it failed.
			if pr, found, err = find(); err != nil || !found {
				return r.settle(ctx, e, store.EffectFailed, map[string]any{}, "Creating the pull request failed: "+createErr.Error())
			}
		} else {
			pr = created
		}
	}
	if pr.Head != commit {
		return r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("Pull request #%d is at head %s, not the displayed delivery commit %s.", pr.Number, report.ShortCommit(pr.Head), report.ShortCommit(commit)))
	}
	return r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Number: pr.Number, Head: pr.Head}, "")
}

// ---- merge ------------------------------------------------------------------

// ValidateMergeActivity merges the pull request only at the confirmed head.
type ValidateMergeActivity struct{ b ValidateFlowBindings }

// Execute merges once.
func (h ValidateMergeActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	return (DeliveryActivity{validate: &h.b, operation: "merge"}).Execute(ctx, opts, req)
}

func (h ValidateMergeActivity) execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	r, err := h.b.remote(ctx, opts, req, graphexec.ValidateMergeAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	pr := decodeEffectResult(r.st.Effects.PR)
	if !effectDone(r.st.Effects.Push) || !effectDone(r.st.Effects.PR) || pr.Number < 1 {
		return done(map[string]any{"acted": false})
	}
	e, waiting, err := r.intent(ctx, store.EffectMerge, fmt.Sprintf("%d@%s", pr.Number, pr.Head))
	if err != nil || !waiting {
		if err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return done(map[string]any{"acted": false})
	}
	// Replay checks the merged state first.
	current, err := r.b.Delivery.code().GetDeliveryPR(ctx, r.target.Repo, pr.Number)
	if err != nil {
		return done(map[string]any{"acted": false}, r.settle(ctx, e, store.EffectUncertain, map[string]any{}, "The pull request could not be read: "+err.Error()))
	}
	if current.Merged {
		return mergeSettled(ctx, r, e, current, pr)
	}
	if head, ok, err := r.headMatches(ctx); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	} else if !ok {
		return done(map[string]any{"acted": false, "stale": true}, r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("The branch head moved to %s; the confirmed head is %s. Nothing was merged.", report.ShortCommit(head), report.ShortCommit(pr.Head))))
	}
	if current.Head != pr.Head {
		return done(map[string]any{"acted": false, "stale": true}, r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("Pull request #%d is at head %s, not the confirmed %s. Nothing was merged.", pr.Number, report.ShortCommit(current.Head), report.ShortCommit(pr.Head))))
	}
	observed, mergeErr, readErr := reconcileDeliveryMerge(ctx, r.b.Delivery.code(), r.target.Repo, pr.Number, pr.Head)
	if readErr != nil {
		reason := "The merge was sent but the result could not be read: " + readErr.Error()
		if mergeErr != nil {
			reason = "Merging reported " + mergeErr.Error() + " and the result could not be read."
		}
		return done(map[string]any{"acted": true}, r.settle(ctx, e, store.EffectUncertain, map[string]any{}, reason))
	}
	if mergeErr != nil && !observed.Merged {
		return done(map[string]any{"acted": true}, r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("Merging pull request #%d failed: %s", pr.Number, mergeErr.Error())))
	}
	current = observed
	if !current.Merged {
		return done(map[string]any{"acted": true}, r.settle(ctx, e, store.EffectUncertain, map[string]any{}, fmt.Sprintf("Pull request #%d is not merged yet.", pr.Number)))
	}
	return mergeSettled(ctx, r, e, current, pr)
}

func mergeSettled(ctx context.Context, r *validateRemote, e store.ValidateEffect, current github.DeliveryPR, pr validateEffectResult) (ActivityResult, error) {
	if current.Head != "" && current.Head != pr.Head {
		return done(map[string]any{"acted": true}, r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("Pull request #%d merged at %s, not the confirmed head %s.", pr.Number, report.ShortCommit(current.Head), report.ShortCommit(pr.Head))))
	}
	return done(map[string]any{"acted": true, "merged": true}, r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Number: pr.Number, Head: pr.Head, MergeSHA: current.MergeSHA}, ""))
}

// ---- close ------------------------------------------------------------------

// ValidateCloseActivity closes the parent and the accepted story issues as
// completed, each checked by numeric id, and only after a succeeded merge for the
// same run and head. Validate succeeds only through it.
type ValidateCloseActivity struct{ b ValidateFlowBindings }

// Execute closes every listed issue.
func (h ValidateCloseActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	return (DeliveryActivity{validate: &h.b, operation: "close"}).Execute(ctx, opts, req)
}

func (h ValidateCloseActivity) execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	r, err := h.b.remote(ctx, opts, req, graphexec.ValidateCloseAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if !effectDone(r.st.Effects.Merge) || r.st.Effects.Close == nil {
		return validateJSONResult("open", map[string]any{"acted": false})
	}
	e := *r.st.Effects.Close
	if e.State == store.EffectSucceeded {
		if err := opts.DB.ResolveOwnerDecisionInstance(ctx, req.InstanceID); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		if _, err := r.b.RefreshValidateReport(ctx, opts, req); err != nil {
			return ActivityResult{Diagnostic: err.Error()}, err
		}
		return validateJSONResult("closed", map[string]any{"acted": false})
	}
	if e.State != store.EffectIntent {
		return validateJSONResult("open", map[string]any{"acted": false})
	}
	set := r.target.CloseSet()
	if e.Target != validateNumbers(set) {
		if err := r.settle(ctx, e, store.EffectFailed, map[string]any{}, "The issues to close changed since the command: "+validateNumbers(set)); err != nil {
			return ActivityResult{}, err
		}
		return validateJSONResult("open", map[string]any{"acted": false})
	}
	if head, ok, err := r.headMatches(ctx); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	} else if !ok {
		if err := r.settle(ctx, e, store.EffectFailed, map[string]any{}, fmt.Sprintf("The branch head moved to %s; the confirmed head is %s. Nothing was closed.", report.ShortCommit(head), report.ShortCommit(r.st.Commit))); err != nil {
			return ActivityResult{}, err
		}
		return validateJSONResult("open", map[string]any{"acted": false, "stale": true})
	}
	var closed []int
	var failures []string
	forge := r.b.Delivery.tickets()
	for _, s := range r.target.Stories {
		if err := forge.SetStoryState(ctx, r.target.ticketRepo(), r.target.Parent.Number, r.target.Parent.ID, s.Number, s.ID, true); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", s.display().Reference(), err.Error()))
			continue
		}
		closed = append(closed, s.Number)
	}
	// The parent closes last, so it never looks done while a story is open.
	if len(failures) == 0 {
		if err := forge.CloseDeliveredParent(ctx, r.target.ticketRepo(), r.target.Parent.Number, r.target.Parent.ID); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", r.target.Parent.display().Reference(), err.Error()))
		} else {
			closed = append(closed, r.target.Parent.Number)
		}
	}
	if len(failures) > 0 {
		if err := r.settle(ctx, e, store.EffectFailed, validateEffectResult{Closed: closed}, "Closing did not finish: "+strings.Join(failures, "; ")); err != nil {
			return ActivityResult{}, err
		}
		return validateJSONResult("open", map[string]any{"acted": true, "closed": closed})
	}
	if err := r.settle(ctx, e, store.EffectSucceeded, validateEffectResult{Closed: closed}, ""); err != nil {
		return ActivityResult{}, err
	}
	if err := opts.DB.ResolveOwnerDecisionInstance(ctx, req.InstanceID); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if _, err := r.b.RefreshValidateReport(ctx, opts, req); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	return validateJSONResult("closed", map[string]any{"acted": true, "closed": closed})
}
