package turn

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/agentresult"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/redact"
	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/store"
)

// ValidateForge is the forge Validate's owner steps use: the delivery calls that
// Bug finalization combines today, plus the follow-up issue calls.
type ValidateForge interface {
	DeliveryCodeForge
	ValidateTickets
}

// ValidateTickets contains ticket lifecycle and follow-up publication only.
type ValidateTickets interface {
	DeliveryCloseForge
	ListFollowupIssues(context.Context, github.Repo) ([]github.Issue, error)
	CreateIssue(context.Context, github.Repo, redact.Body, redact.Body) (github.Issue, error)
	SetStoryState(ctx context.Context, repo github.Repo, parentNumber int, parentID int64, number int, issueID int64, completed bool) error
	// UpdateIssue writes the ticked criteria into a story body.
	UpdateIssue(context.Context, github.Repo, int, redact.Body, redact.Body) (github.Issue, error)
	// AddIssueLabel labels a GitHub follow-up bug so the Bug workflow admits it.
	AddIssueLabel(ctx context.Context, repo github.Repo, number int, label string) error
}

// ValidateIssueRef names one issue by number and numeric id. A story issue
// also carries its story key, title and frozen approved revision and body, so
// the report links its row and the story's criteria can be ticked.
type ValidateIssueRef struct {
	Display  ticketDisplay
	Number   int
	ID       int64
	Key      string
	Title    string
	Revision string
	Body     string
}

// ValidateDeliveryTarget is where an accepted run is delivered and which issues
// its close completes: the parent and the accepted story issues.
type ValidateDeliveryTarget struct {
	Task    naming.Ref
	Repo    github.Repo
	Branch  string
	Base    string
	Parent  ValidateIssueRef
	Stories []ValidateIssueRef
	BotID   int64
	// Generation is the plan generation the stories were approved in.
	Generation int
}

// ticketRepo is the container the ticket bridge addresses for this delivery:
// the task ref's own container (a Linear team/project for a Linear session),
// falling back to the code repository when the task names none.
func (t ValidateDeliveryTarget) ticketRepo() github.Repo {
	if t.Task.Owner != "" {
		return github.RepoFromRef(t.Task)
	}
	return t.Repo
}

// CloseSet is the issue numbers a close command lists: the parent and the
// accepted story issues.
func (t ValidateDeliveryTarget) CloseSet() []int {
	out := []int{t.Parent.Number}
	for _, s := range t.Stories {
		out = append(out, s.Number)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ValidateDelivery supplies the trusted context of the owner steps. Every value
// comes from factory state, never from agent or comment text.
type ValidateDelivery struct {
	Forge    ValidateForge
	Code     DeliveryCodeForge
	Tickets  ValidateTickets
	Redactor *redact.Redactor
	// Target names the repository, branch, base, parent and accepted stories.
	Target func(ctx context.Context, opts Options, req ActivityRequest) (ValidateDeliveryTarget, error)
	// Head reads the current head of the feature branch in the task worktree.
	Head func(ctx context.Context) (string, error)
	// Publish pushes the tested commit to the feature branch, without force and
	// only while the remote branch is still at expectedHead ("" when absent).
	Publish func(ctx context.Context, commit, expectedHead string) error
	// OwnerID is the resolved numeric owner identity.
	OwnerID func(ctx context.Context, opts Options) (int64, error)
}

func (d ValidateDelivery) ready() bool {
	return d.code() != nil && d.tickets() != nil && d.Redactor != nil && d.Target != nil && d.Head != nil && d.Publish != nil && d.OwnerID != nil
}

// validateWorkflowComment judges the one comment the Validate graph publishes
// as its owner wait: a question about what is open.
func validateWorkflowComment(_ store.GraphNodeAttempt, kind string, candidate agentresult.Result, scope agentresult.Context) error {
	if kind != "question" {
		return fmt.Errorf("the Validate graph publishes no %s comment", kind)
	}
	if scope.Mode != "validate" {
		return errors.New("a Validate question belongs to a Validate invocation")
	}
	if candidate.Outcome != "incomplete" || strings.TrimSpace(candidate.Comment) == "" || strings.TrimSpace(candidate.Reason) == "" {
		return errors.New("a Validate question is an incomplete result with a comment and a reason")
	}
	return nil
}

// renderValidateComment lays out the owner wait: where the run stands, what is
// open and the exact commands.
func renderValidateComment(candidate agentresult.Result, _ string, _ naming.Ref, _ string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(candidate.Comment))
	b.WriteString("\n\n")
	for _, q := range candidate.Questions {
		b.WriteString("- " + strings.TrimSpace(q.Text) + questionOptionLines(q) + "\n")
	}
	b.WriteString("\n" + strings.TrimSpace(candidate.Reason))
	return b.String()
}

// ValidateReportActivity keeps the one report comment current. It never changes
// workflow state, and a failed post or edit never fails the step: the records
// are the truth and the next refresh catches up.
type ValidateReportActivity struct{ b ValidateFlowBindings }

// Execute refreshes the report.
func (h ValidateReportActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	if _, err := loadValidateStep(ctx, opts, req, h.b.Profile, graphexec.ValidateReportAction); err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	refreshed, err := h.b.RefreshValidateReport(ctx, opts, req)
	payload := map[string]any{"refreshed": refreshed}
	if err != nil {
		payload["error"] = clipText(err.Error(), 300)
		if opts.Logger != nil {
			opts.Logger.Warn("validate report refresh failed; the next step catches up", slog.Int64("instance_id", req.InstanceID), slog.Any("error", err))
		}
	}
	return validateJSONResult("done", payload)
}

// RefreshValidateReport builds the report from the records and posts or edits
// the one comment. It reports whether the comment changed.
func (b ValidateFlowBindings) RefreshValidateReport(ctx context.Context, opts Options, req ActivityRequest) (changed bool, err error) {
	if opts.ResearchReporter == nil {
		return false, errors.New("validate report requires the factory reporter")
	}
	unlock, err := opts.ResearchReporter.lockValidateReport(ctx, req.InstanceID)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	st, err := LoadValidateState(ctx, opts, b.Profile, req.InstanceID)
	if err != nil {
		return false, err
	}
	report, err := opts.DB.GetValidateReport(ctx, req.InstanceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	// Agent text and command output are redacted before any clip, so a
	// shortened line cannot hide the end of a secret from redaction.
	shown, err := opts.ResearchReporter.redactValidateState(ctx, st)
	if err != nil {
		return false, err
	}
	return opts.ResearchReporter.ReportValidate(ctx, req.InstanceID, st.Revision, report.Notice, renderValidateReport(shown, report.Notice), b.now(opts))
}

// lockValidateReport serializes the report refresh of one instance.
func (r *Reporter) lockValidateReport(ctx context.Context, instanceID int64) (func() error, error) {
	instance, err := r.db.GetGraphInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	session, err := r.db.GetSession(ctx, instance.SessionID)
	if err != nil {
		return nil, err
	}
	dir := r.storyLockDir
	if dir == "" {
		dir = filepath.Dir(r.db.Path())
	}
	return r.db.LockValidateReport(ctx, session.TaskRef, dir)
}

// redactValidateState redacts the reviewer's text, the owner's check notes and
// the suite output the report shows.
func (r *Reporter) redactValidateState(ctx context.Context, st ValidateState) (ValidateState, error) {
	safe := func(text string) (string, error) {
		if strings.TrimSpace(text) == "" {
			return text, nil
		}
		body, err := r.renderer.RenderReportDelivery(ctx, text, "")
		return body.String(), err
	}
	var err error
	st.Findings = slices.Clone(st.Findings)
	for i := range st.Findings {
		if st.Findings[i].Summary, err = safe(st.Findings[i].Summary); err != nil {
			return st, err
		}
		if v := st.Findings[i].Verdict; v != nil {
			copied := *v
			if copied.Evidence, err = safe(copied.Evidence); err != nil {
				return st, err
			}
			st.Findings[i].Verdict = &copied
		}
	}
	st.Failures = slices.Clone(st.Failures)
	for i := range st.Failures {
		if st.Failures[i].OutputTail, err = safe(st.Failures[i].OutputTail); err != nil {
			return st, err
		}
		if st.Failures[i].Reason, err = safe(st.Failures[i].Reason); err != nil {
			return st, err
		}
	}
	return st, nil
}

// ReportValidate posts the Validate report once under a stable identity and then
// edits it in place. An unchanged digest skips the edit. The report row keeps
// the comment id, the revision and the last rendered digest.
func (r *Reporter) ReportValidate(ctx context.Context, instanceID int64, revision, notice, text string, now time.Time) (bool, error) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	saved, err := r.db.GetValidateReport(ctx, instanceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if err == nil && saved.Digest == digest && saved.CommentID != 0 {
		return false, nil
	}
	instance, err := r.db.GetGraphInstance(ctx, instanceID)
	if err != nil {
		return false, err
	}
	session, err := r.db.GetSession(ctx, instance.SessionID)
	if err != nil {
		return false, err
	}
	ref, err := naming.ParseRef(session.TaskRef)
	if err != nil {
		return false, err
	}
	intent := r.deliveryIntent(ref, ref, session.ID, 0, 0, fmt.Sprintf("validate-report:%d", instanceID))
	delivery, err := r.upsertValidateComment(ctx, intent, ref, text)
	if err != nil {
		return false, err
	}
	return true, r.db.PutValidateReport(ctx, store.ValidateReport{InstanceID: instanceID, CommentID: delivery.CommentID, Marker: intent.Marker, Revision: revision, Digest: digest, Notice: notice, UpdatedAt: now})
}

// upsertValidateComment posts a Validate comment once under its delivery
// identity and then edits it in place.
func (r *Reporter) upsertValidateComment(ctx context.Context, intent store.ReportDelivery, destination naming.Ref, text string) (store.ReportDelivery, error) {
	// A factory notice to the owner answers no input, so completing it consumes
	// nothing. Plan notices are the same kind of delivery.
	intent.TriggerNamespace = store.PlanNoticeNamespace
	delivery, err := r.db.GetReportDelivery(ctx, intent.Key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if _, err = r.deliver(ctx, intent, func() (redact.Body, error) { return r.renderer.RenderReportDelivery(ctx, text, "") }); err != nil {
			return delivery, err
		}
		return r.db.GetReportDelivery(ctx, intent.Key)
	case err != nil:
		return delivery, err
	}
	if delivery.CommentID == 0 || !delivery.Completed {
		if _, err = r.dispatchDelivery(ctx, delivery); err != nil {
			return delivery, err
		}
		if delivery, err = r.db.GetReportDelivery(ctx, intent.Key); err != nil {
			return delivery, err
		}
	}
	if delivery.CommentID == 0 {
		return delivery, errors.New("the validate comment is not confirmed yet")
	}
	editor, ok := r.forge.(CommentEditor)
	if !ok {
		return delivery, errors.New("the validate comment cannot be edited in place")
	}
	body, err := r.renderer.RenderReportDelivery(ctx, text, intent.Marker)
	if err != nil {
		return delivery, err
	}
	return delivery, editor.EditComment(ctx, github.RepoFromRef(destination), delivery.CommentID, body)
}

// saveValidateNotice keeps the last refusal (or clears it) on the report row
// without touching the comment id or the rendered digest.
func saveValidateNotice(ctx context.Context, opts Options, instanceID int64, revision, notice string, at time.Time) error {
	saved, err := opts.DB.GetValidateReport(ctx, instanceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	saved.InstanceID, saved.Revision, saved.Notice, saved.UpdatedAt = instanceID, revision, notice, at
	return opts.DB.PutValidateReport(ctx, saved)
}

// ValidateAskActivity publishes the one owner wait. Its source is the resolve
// step, so the owner's reply re-enters the run at the resolve step.
type ValidateAskActivity struct{ b ValidateFlowBindings }

// Execute posts the question and opens the owner wait.
func (h ValidateAskActivity) Execute(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	step, err := loadValidateStep(ctx, opts, req, h.b.Profile, graphexec.ValidateAskAction)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if opts.ResearchReporter == nil {
		return ActivityResult{}, errors.New("validate wait requires the factory reporter")
	}
	source, err := opts.DB.LatestGraphNodeAttempt(ctx, req.InstanceID, step.node.Attrs["lf_source"])
	if err != nil {
		return ActivityResult{}, fmt.Errorf("find the step the owner's reply resumes: %w", err)
	}
	if source.Status != store.GraphSucceeded {
		return ActivityResult{}, errors.New("the step the owner's reply resumes has not finished")
	}
	st, err := LoadValidateState(ctx, opts, h.b.Profile, req.InstanceID)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	report, err := opts.DB.GetValidateReport(ctx, req.InstanceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}
	candidate := validateQuestionCandidate(st, report.Notice)
	answer, err := latestValidateAnswer(ctx, opts, h.b.Profile, req.InstanceID)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	if answer != nil {
		candidate.Comment = validateAnswerText(*answer) + "\n\n" + candidate.Comment
	}
	policy := ValidateWorkflowPolicy()
	scope := policy.baseContext(true)
	posted, key, err := opts.ResearchReporter.ReportWorkflowCandidate(ctx, source, req.Node, "question", candidate, scope, "", policy)
	if err != nil {
		return ActivityResult{Diagnostic: err.Error()}, err
	}
	payload, err := json.Marshal(struct {
		DeliveryKey string `json:"delivery_key"`
		CommentID   int64  `json:"comment_id"`
		Revision    string `json:"revision"`
	}{key, posted.CommentID, st.Revision})
	if err != nil {
		return ActivityResult{}, err
	}
	return ActivityResult{Outcome: "published", Kind: store.GraphOutputJSON, Output: payload}, nil
}

// validateQuestionCandidate is the short owner wait under the report: what
// the last reply did when it changed nothing, and what the owner can reply.
func validateQuestionCandidate(st ValidateState, notice string) agentresult.Result {
	comment := fmt.Sprintf("Validate is waiting for you on commit `%s`; the report above shows the result.", report.ShortCommit(st.Commit))
	if n := strings.TrimSpace(notice); n != "" {
		comment += "\n\n**Your last reply changed nothing:** " + clipRunes(oneLine(n), 600)
	}
	return agentresult.Result{Outcome: "incomplete", Comment: comment, Reason: validateCommandHelp, Payload: agentresult.Payload{Validate: &agentresult.Validate{}}}
}

func (d ValidateDelivery) code() DeliveryCodeForge {
	if d.Code != nil {
		return d.Code
	}
	return d.Forge
}
func (d ValidateDelivery) tickets() ValidateTickets {
	if d.Tickets != nil {
		return d.Tickets
	}
	return d.Forge
}

func (s ValidateIssueRef) display() ticketDisplay {
	if s.Display.Label != "" {
		return s.Display
	}
	return ticketDisplay{Label: fmt.Sprintf("#%d", s.Number)}
}

// story finds the delivery target issue of a story key.
func (t *ValidateDeliveryTarget) story(key string) (ValidateIssueRef, bool) {
	for _, s := range t.Stories {
		if s.Key == key {
			return s, true
		}
	}
	return ValidateIssueRef{}, false
}
