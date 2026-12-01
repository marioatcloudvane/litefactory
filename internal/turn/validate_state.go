package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
)

// Finding states as the owner sees them. They are computed from records only.
const (
	findingSatisfied     = "satisfied"
	findingOwnerPassed   = "owner passed"
	findingAwaitingCheck = "awaiting owner check"
	findingOwnerFailed   = "owner failed"
	findingOpen          = "open"
	// findingNotReviewed marks an item the reviewer gave no usable result
	// for. The owner may still check a criterion; only a new review settles
	// the code review.
	findingNotReviewed = "not reviewed"
)

// ValidateFinding is one criterion or the code review of a story, with the
// owner's check applied. Its ID is stable: the story key, a colon, and the
// criterion id or the review name.
type ValidateFinding struct {
	ID        string
	Story     string
	Name      string
	Criterion bool
	Status    string
	Class     string
	Summary   string
	Checks    []string
	State     string
	// Blocking findings keep the report red: every criterion, and a code
	// review the reviewer classified blocking.
	Blocking bool
	Verdict  *store.ValidateVerdict
}

// ValidateDeliveryRows holds the retained remote effects of a run by kind.
type ValidateDeliveryRows struct {
	Push, PR, Merge, Close *store.ValidateEffect
}

// ValidateState is everything the report, the commands and the delivery steps
// read. It is built from records only and is never cached.
type ValidateState struct {
	InstanceID int64
	// Commit is the tested commit; it is the only commit Validate delivers.
	Commit   string
	Suite    validateSuiteOutput
	Assessed bool
	Outcome  string
	Reason   string
	Handback *ValidateHandback
	Reviews  []store.ValidateReview
	Stories  []ValidateJoinedStory
	Findings []ValidateFinding
	Effects  ValidateDeliveryRows
	// Revision is an internal fingerprint of everything above. The owner never
	// has to repeat it; it only tells the factory the report changed.
	Revision string
	// Open lists what keeps the report red, in plain words.
	Open []string
	// Green is true when the suite passed, the reviewer gave a result and no
	// criterion or blocking review is open.
	Green bool
	// Reimplement says the graph declares the step that hands the findings
	// back to Implement.
	Reimplement bool
	// Reimplementing says this run already handed its tested commit back.
	Reimplementing bool
	// Failures are the failing suite commands of the tested commit.
	Failures []HandbackFailure
}

// finding looks a finding up by its stable id, or by its bare criterion name
// when that name belongs to one story only.
func (s ValidateState) finding(id string) (ValidateFinding, bool) {
	var byName []ValidateFinding
	for _, f := range s.Findings {
		if f.ID == id {
			return f, true
		}
		if f.Name == id {
			byName = append(byName, f)
		}
	}
	if len(byName) == 1 {
		return byName[0], true
	}
	return ValidateFinding{}, false
}

// validateSuiteNodeName finds the node that runs the suite in a profile.
func validateSuiteNodeName(profile *graphexec.Profile) string {
	for _, n := range profile.Nodes {
		if n.Action == graphexec.ValidateSuiteAction {
			return n.Name
		}
	}
	return ""
}

// LoadValidateState reads the records of one Validate run on its tested commit.
// It changes nothing.
func LoadValidateState(ctx context.Context, opts Options, profile *graphexec.Profile, instanceID int64) (ValidateState, error) {
	st := ValidateState{InstanceID: instanceID}
	suite, err := latestValidateSuite(ctx, opts, instanceID, validateSuiteNodeName(profile))
	if err != nil {
		return st, err
	}
	st.Suite, st.Commit = suite.Output, suite.Output.Commit
	if st.Reviews, err = opts.DB.ListValidateReviews(ctx, instanceID, st.Commit); err != nil {
		return st, err
	}
	outcome, err := opts.DB.GetValidateOutcome(ctx, instanceID, st.Commit)
	switch {
	case err == nil:
		st.Assessed, st.Outcome, st.Reason = true, outcome.Outcome, outcome.Reason
		if err := json.Unmarshal(outcome.Assessment, &st.Stories); err != nil {
			return st, fmt.Errorf("the stored assessment is unreadable: %w", err)
		}
		if len(outcome.Handback) > 0 {
			var h ValidateHandback
			if err := json.Unmarshal(outcome.Handback, &h); err == nil {
				st.Handback = &h
			}
		}
	case errors.Is(err, store.ErrNotFound):
	default:
		return st, err
	}
	verdicts, err := opts.DB.ListValidateVerdicts(ctx, instanceID, st.Commit, false)
	if err != nil {
		return st, err
	}
	effects, err := opts.DB.ListValidateEffects(ctx, instanceID)
	if err != nil {
		return st, err
	}
	for i := range effects {
		e := effects[i]
		if e.Commit != st.Commit {
			continue
		}
		switch e.Kind {
		case store.EffectPush:
			st.Effects.Push = &e
		case store.EffectPR:
			st.Effects.PR = &e
		case store.EffectMerge:
			st.Effects.Merge = &e
		case store.EffectClose:
			st.Effects.Close = &e
		}
	}
	verdictOf := map[string]*store.ValidateVerdict{}
	for i := range verdicts {
		verdictOf[verdicts[i].Criterion] = &verdicts[i]
	}
	for _, story := range st.Stories {
		unresolved := len(story.Unresolved) > 0
		for _, c := range story.Criteria {
			f := ValidateFinding{ID: story.Story + ":" + c.Name, Story: story.Story, Name: c.Name, Criterion: true, Status: c.Status, Class: c.Classification, Blocking: true}
			f.Summary, f.Checks = findingEvidence(c.Evidence)
			f.Verdict = verdictOf[f.ID]
			switch {
			case f.Verdict != nil && f.Verdict.Verdict == store.VerdictPass:
				f.State = findingOwnerPassed
			case f.Verdict != nil:
				f.State = findingOwnerFailed
			case unresolved:
				f.State = findingNotReviewed
			case c.Status == "satisfied":
				f.State = findingSatisfied
			case c.Status == "unverified":
				f.State = findingAwaitingCheck
			default:
				f.State = findingOpen
			}
			st.Findings = append(st.Findings, f)
		}
		for _, r := range story.Reviews {
			f := ValidateFinding{ID: story.Story + ":" + r.Name, Story: story.Story, Name: r.Name, Status: r.Status, Class: r.Classification, Blocking: r.Classification == "blocking"}
			f.Summary, f.Checks = findingEvidence(r.Evidence)
			switch {
			case unresolved:
				f.State = findingNotReviewed
			case r.Status == "satisfied":
				f.State = findingSatisfied
			default:
				f.State = findingOpen
			}
			st.Findings = append(st.Findings, f)
		}
	}
	for _, n := range profile.Nodes {
		st.Reimplement = st.Reimplement || n.Action == graphexec.ValidateImplementAction
	}
	if err := st.loadFailures(ctx, opts); err != nil {
		return st, err
	}
	if st.Reimplement {
		if st.Reimplementing, err = validateImplementStarted(ctx, opts, instanceID, st.Commit); err != nil {
			return st, err
		}
	}
	st.computeOpen()
	st.Revision = st.revision()
	return st, nil
}

// loadFailures keeps the failing suite commands of the tested commit: the
// handback's when there is one, else the retained suite run's.
func (s *ValidateState) loadFailures(ctx context.Context, opts Options) error {
	s.Failures = nil
	if s.Handback != nil && len(s.Handback.Failures) > 0 {
		s.Failures = slices.Clone(s.Handback.Failures)
		return nil
	}
	if s.Suite.Outcome == store.SuitePassed || s.Suite.Outcome == "" {
		return nil
	}
	if s.Suite.RunID > 0 {
		failures, err := suiteFailures(ctx, opts.DB, s.Suite.RunID)
		if err != nil {
			return err
		}
		s.Failures = failures
	}
	if len(s.Failures) == 0 {
		s.Failures = []HandbackFailure{{Command: "full suite", Reason: firstNonBlank(s.Suite.Reason, "the suite did not pass")}}
	}
	return nil
}

// suiteFailures lists the commands of a suite run that did not pass.
func suiteFailures(ctx context.Context, db *store.DB, runID int64) ([]HandbackFailure, error) {
	commands, err := db.SuiteCommands(ctx, runID)
	if err != nil {
		return nil, err
	}
	var out []HandbackFailure
	for _, c := range commands {
		if c.State == store.SuitePassed {
			continue
		}
		out = append(out, HandbackFailure{Command: strings.Join(c.Argv, " "), Argv: slices.Clone(c.Argv), Exit: c.Exit, Reason: c.Reason, OutputTail: c.OutputTail, SuiteRecord: fmt.Sprintf("suite run %d, command %d", c.RunID, c.Position)})
	}
	return out, nil
}

func findingEvidence(ev []agent.EvidenceExplanation) (string, []string) {
	var parts, checks []string
	for _, e := range ev {
		if s := strings.TrimSpace(e.Summary); s != "" {
			parts = append(parts, s)
		}
		checks = append(checks, e.CheckIDs...)
	}
	return clipRunes(strings.Join(parts, " "), validateFindingTextLimit), checks
}

// validateFindingTextLimit bounds one finding's text as it is kept.
const validateFindingTextLimit = 4096

// computeOpen lists what keeps the report red and sets Green.
func (s *ValidateState) computeOpen() {
	s.Open = nil
	if s.Suite.Outcome != store.SuitePassed {
		s.Open = append(s.Open, fmt.Sprintf("The tests did not pass (%s).", s.Suite.Outcome))
	}
	if !s.Assessed {
		s.Open = append(s.Open, "The review of this commit is not recorded yet.")
	}
	notReviewed := false
	for _, f := range s.Findings {
		switch {
		case f.State == findingNotReviewed && !f.Criterion:
			notReviewed = true
		case f.State == findingNotReviewed:
			s.Open = append(s.Open, fmt.Sprintf("`%s` was not reviewed; check it yourself.", f.ID))
		case f.State == findingAwaitingCheck:
			s.Open = append(s.Open, fmt.Sprintf("`%s` needs your check.", f.ID))
		case f.State == findingOwnerFailed:
			s.Open = append(s.Open, fmt.Sprintf("`%s` failed your check.", f.ID))
		case f.State == findingOpen && f.Blocking:
			s.Open = append(s.Open, fmt.Sprintf("`%s` is not met.", f.ID))
		}
	}
	if notReviewed {
		s.Open = append(s.Open, "The reviewer gave no usable result: "+reviewerReason(s.Reviews)+".")
	}
	s.Green = len(s.Open) == 0
}

// reviewerReason is the recorded reason the reviewer has no usable result.
func reviewerReason(reviews []store.ValidateReview) string {
	if len(reviews) == 0 {
		return "not run"
	}
	r := reviews[len(reviews)-1]
	if strings.TrimSpace(r.Reason) != "" {
		return r.State + ", " + clipText(r.Reason, 160)
	}
	return r.State
}

// clipRunes keeps text within limit characters, marking a cut with an ellipsis.
func clipRunes(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	return string(r[:limit-1]) + "…"
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// revision is a short digest of everything the report shows. It changes when
// anything the owner sees changes, so an unchanged report is not edited.
func (s ValidateState) revision() string {
	h := sha256.New()
	fmt.Fprintf(h, "run=%d\ncommit=%s\nsuite=%s/%d\noutcome=%s\n", s.InstanceID, s.Commit, s.Suite.Outcome, s.Suite.RunID, s.Outcome)
	for _, f := range s.Findings {
		fmt.Fprintf(h, "finding=%s|%s|%s", f.ID, f.Status, f.State)
		if f.Verdict != nil {
			fmt.Fprintf(h, "|verdict=%s@%d", f.Verdict.Verdict, f.Verdict.CommentID)
		}
		h.Write([]byte("\n"))
	}
	var effects []store.ValidateEffect
	for _, e := range []*store.ValidateEffect{s.Effects.Push, s.Effects.PR, s.Effects.Merge, s.Effects.Close} {
		if e != nil {
			effects = append(effects, *e)
		}
	}
	sort.Slice(effects, func(i, j int) bool { return effects[i].ID < effects[j].ID })
	for _, e := range effects {
		fmt.Fprintf(h, "effect=%s|%s|%s|%d\n", e.Kind, e.Target, e.State, e.ConfirmCommentID)
	}
	if s.Reimplementing {
		h.Write([]byte("reimplementing\n"))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// validateEffectResult decodes the result of a succeeded or partial effect.
type validateEffectResult struct {
	Head           string `json:"head,omitempty"`
	Number         int    `json:"number,omitempty"`
	MergeSHA       string `json:"merge_sha,omitempty"`
	Issue          int    `json:"issue,omitempty"`
	IssueReference string `json:"issue_reference,omitempty"`
	Closed         []int  `json:"closed,omitempty"`
}

func decodeEffectResult(e *store.ValidateEffect) validateEffectResult {
	var r validateEffectResult
	if e != nil {
		_ = json.Unmarshal(e.Result, &r)
	}
	return r
}

func effectDone(e *store.ValidateEffect) bool { return e != nil && e.State == store.EffectSucceeded }

// validateNumbers renders issue numbers the way the close command lists them.
func validateNumbers(numbers []int) string {
	sorted := slices.Clone(numbers)
	slices.Sort(sorted)
	parts := make([]string, len(sorted))
	for i, n := range sorted {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, " ")
}
