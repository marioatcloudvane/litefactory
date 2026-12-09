package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/testscope"
)

// validateSavedSources are the Implement graph nodes whose saved answer is the
// test engineer's: its one-time setup, the planned tests and a triage test fix.
// Their records are keyed by these names (see testsSavedRecord).
var validateSavedSources = []string{"test_setup", "test_engineer", "test_fix"}

// validateTestNeedsLimit bounds the environment needs the report repeats.
const validateTestNeedsLimit = 1500

// ValidateTestFacts are the test records of the parent's Implement generation
// the Validate report shows in its own sections. They are read from records
// only; a parent without Implement records leaves them empty.
type ValidateTestFacts struct {
	// Generation is the managed feature generation read, 0 when none.
	Generation int64
	// Needs is the test manager's recorded environment needs.
	Needs string
	// Saved are the test, state and pipeline files each test engineer node
	// saved, by node name, in validateSavedSources order.
	Saved []ValidateSavedFiles
	// Quarantines are every quarantine of the parent, sorted by test, then
	// creation time and id; Active says it had not expired when loaded.
	Quarantines []ValidateQuarantine
	// SuiteRunID and SuiteCommit name the latest Implement suite run of the
	// generation, 0 and empty when none ran.
	SuiteRunID  int64
	SuiteCommit string
	// AutoCriteria counts the (Auto) criteria of the approved stories;
	// Unproved are those without a passing test entry, by story and criterion.
	AutoCriteria int
	Unproved     []ValidateUnprovedCriterion
}

// ValidateSavedFiles are the files one test engineer node saved.
type ValidateSavedFiles struct {
	Source string
	Files  []string
}

// ValidateQuarantine is a recorded quarantine and whether it was active.
type ValidateQuarantine struct {
	store.ImplementQuarantine
	Active bool
}

// ValidateUnprovedCriterion is an (Auto) criterion whose test-plan entries have
// no passing test in the latest Implement suite run.
type ValidateUnprovedCriterion struct {
	Story, Criterion string
	TPIDs            []string
}

// loadTestFacts reads the Implement test records of the run's parent: the
// Validate run is on the parent task, whose session the Implement coordinator
// shares. Missing records leave the facts empty.
func (s *ValidateState) loadTestFacts(ctx context.Context, opts Options) error {
	s.Tests = ValidateTestFacts{}
	instance, err := opts.DB.GetGraphInstance(ctx, s.InstanceID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	session, err := opts.DB.GetSession(ctx, instance.SessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	parent := session.TaskRef
	quarantines, err := opts.DB.ListImplementQuarantines(ctx, parent)
	if err != nil {
		return err
	}
	now := graphNow(opts)
	for _, q := range quarantines {
		s.Tests.Quarantines = append(s.Tests.Quarantines, ValidateQuarantine{ImplementQuarantine: q, Active: q.ExpiresAt.After(now)})
	}
	slices.SortFunc(s.Tests.Quarantines, func(a, b ValidateQuarantine) int {
		if c := strings.Compare(a.TestID, b.TestID); c != 0 {
			return c
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	feature, err := opts.DB.GetManagedFeature(ctx, parent)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	generation := int64(feature.Generation)
	s.Tests.Generation = generation
	if raw, err := opts.DB.LatestSessionGraphRecord(ctx, session.ID, testNeedsRecord(generation)); err == nil {
		var out testPrepOutput
		if json.Unmarshal(raw, &out) == nil {
			s.Tests.Needs = strings.TrimSpace(out.Needs)
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	for _, source := range validateSavedSources {
		raw, err := opts.DB.LatestSessionGraphRecord(ctx, session.ID, testsSavedRecord(source, generation))
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		var out testPrepOutput
		if json.Unmarshal(raw, &out) != nil {
			continue
		}
		saved := ValidateSavedFiles{Source: source}
		for _, p := range out.Files {
			if testscope.IsTestPath(p) || testscope.IsStatePath(p) || testscope.IsPipelinePath(p) {
				saved.Files = append(saved.Files, p)
			}
		}
		slices.Sort(saved.Files)
		saved.Files = slices.Compact(saved.Files)
		if len(saved.Files) > 0 {
			s.Tests.Saved = append(s.Tests.Saved, saved)
		}
	}
	green := map[string]bool{}
	run, err := opts.DB.LatestImplementSuiteRun(ctx, parent, generation)
	switch {
	case err == nil:
		s.Tests.SuiteRunID, s.Tests.SuiteCommit = run.ID, run.Commit
		tests, err := opts.DB.ImplementSuiteTests(ctx, run.ID)
		if err != nil {
			return err
		}
		for _, t := range tests {
			if t.Green() {
				green[t.TestID] = true
			}
		}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	revisions, err := opts.DB.ListApprovedStoryRevisions(ctx, parent, feature.Generation)
	if err != nil {
		return err
	}
	slices.SortFunc(revisions, func(a, b store.ApprovedStoryRevision) int { return strings.Compare(a.Key, b.Key) })
	for _, rev := range revisions {
		for _, c := range autoCriteria(rev.Body) {
			s.Tests.AutoCriteria++
			if !testProved(c.TPIDs, green) {
				s.Tests.Unproved = append(s.Tests.Unproved, ValidateUnprovedCriterion{Story: rev.Key, Criterion: c.ID, TPIDs: c.TPIDs})
			}
		}
	}
	return nil
}

// testProved reports whether a passing test carries one of the TP ids.
func testProved(ids []string, green map[string]bool) bool {
	var tokens []string
	for _, id := range ids {
		if t := testscope.TPToken(id); t != "" {
			tokens = append(tokens, t)
		}
	}
	if len(tokens) == 0 {
		return false
	}
	for id := range green {
		if carriesToken(id, tokens) {
			return true
		}
	}
	return false
}

// storyAutoCriterion is an (Auto) criterion of a story and the TP ids of the
// test-plan entries that cover it.
type storyAutoCriterion struct {
	ID    string
	TPIDs []string
}

// planContentPrefix starts the hidden plan-content line of a published story.
const planContentPrefix = "<!-- lf:plan-content v=1 data="

var (
	// autoTPLine is a visible test-plan line: a TP id at its start, behind an
	// optional list marker, bold or table bar.
	autoTPLine = regexp.MustCompile(`^[\s>*|-]*\**(TP-[0-9]+)\b`)
	// autoCriterionLine is a visible acceptance criterion: a list item,
	// optionally a checkbox, that starts with a criterion id.
	autoCriterionLine = regexp.MustCompile(`^\s*(?:[-*+]|[0-9]+[.)])\s+(?:\[[ xX]\]\s+)?[*_` + "`" + `]*(AC(?:[-_.][A-Za-z0-9]+)+)\b`)
	// autoCriterionID is an acceptance criterion id.
	autoCriterionID = regexp.MustCompile(`\bAC(?:[-_.][A-Za-z0-9]+)+\b`)
)

// autoCriteria reads the (Auto) criteria of an approved story body, in body
// order, each with the TP ids that cover it.
//
// The reading: the published story carries its plan draft as JSON in the
// hidden plan-content comment; a criterion is (Auto) when its proof_method
// starts with "(Auto)", and its TP ids are the test entries whose covers list
// names it. A body without that comment (a shortened body, or one written by
// hand) falls back to the visible text with HTML entities decoded: a list
// item "- [ ] AC-nnn: ..." that carries "(Auto)" is an (Auto) criterion, and a
// test-plan line "- TP-nnn ... covers AC-nnn, ..." covers the criterion ids
// after the word "covers".
func autoCriteria(body string) []storyAutoCriterion {
	if draft, ok := planContent(body); ok {
		var out []storyAutoCriterion
		for _, c := range draft.Criteria {
			if !strings.HasPrefix(strings.TrimSpace(c.ProofMethod), "(Auto)") {
				continue
			}
			ac := storyAutoCriterion{ID: c.ID}
			for _, t := range draft.Tests {
				if slices.Contains(t.Covers, c.ID) && !slices.Contains(ac.TPIDs, t.ID) {
					ac.TPIDs = append(ac.TPIDs, t.ID)
				}
			}
			out = append(out, ac)
		}
		return out
	}
	visible := html.UnescapeString(body)
	covers := map[string][]string{}
	var out []storyAutoCriterion
	for _, line := range strings.Split(visible, "\n") {
		if m := autoCriterionLine.FindStringSubmatch(line); m != nil {
			if strings.Contains(line, "(Auto)") && !slices.ContainsFunc(out, func(c storyAutoCriterion) bool { return c.ID == m[1] }) {
				out = append(out, storyAutoCriterion{ID: m[1]})
			}
			continue
		}
		m := autoTPLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		_, rest, ok := strings.Cut(line, "covers")
		if !ok {
			continue
		}
		for _, id := range autoCriterionID.FindAllString(rest, -1) {
			if !slices.Contains(covers[id], m[1]) {
				covers[id] = append(covers[id], m[1])
			}
		}
	}
	for i := range out {
		out[i].TPIDs = covers[out[i].ID]
	}
	return out
}

// planContent decodes the hidden plan-content comment of a story body.
func planContent(body string) (planbrief.PlanDraft, bool) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, planContentPrefix) || !strings.HasSuffix(line, "-->") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, planContentPrefix), "-->"))
		var draft planbrief.PlanDraft
		if json.Unmarshal([]byte(raw), &draft) == nil {
			return draft, true
		}
	}
	return planbrief.PlanDraft{}, false
}

// renderValidateTestFacts writes the report's three test sections: the
// environment and pipeline changes, the quarantined tests and the (Auto)
// criteria without a passing test entry.
func renderValidateTestFacts(onLinear bool, t ValidateTestFacts) string {
	var b strings.Builder
	cell := func(text string) string { return planTableCellFor(onLinear, text) }
	b.WriteString("**Environment and pipeline changes**\n\n")
	if t.Needs == "" && len(t.Saved) == 0 {
		b.WriteString("None recorded.\n\n")
	} else {
		if t.Needs != "" {
			b.WriteString("- Environment needs (test manager): " + cell(clipText(t.Needs, validateTestNeedsLimit)) + "\n")
		}
		for _, s := range t.Saved {
			files := make([]string, len(s.Files))
			for i, f := range s.Files {
				files[i] = codeSpanFor(oneLine(f))
			}
			fmt.Fprintf(&b, "- Saved by %s: %s\n", codeSpanFor(s.Source), strings.Join(files, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("**Quarantined tests**\n\n")
	if len(t.Quarantines) == 0 {
		b.WriteString("None.\n\n")
	} else {
		b.WriteString("| Test | Issue | Author | Expires | State |\n|---|---|---|---|---|\n")
		for _, q := range t.Quarantines {
			state := "expired"
			if q.Active {
				state = "active"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", codeSpanFor(oneLine(clipText(q.TestID, 300))), cell(q.Issue), cell(q.Author), q.ExpiresAt.UTC().Format(time.RFC3339), state)
		}
		b.WriteString("\n")
	}
	b.WriteString("**Test-proved criteria**\n\n")
	if t.SuiteRunID != 0 {
		fmt.Fprintf(&b, "Latest Implement suite run %d on commit `%s`.\n\n", t.SuiteRunID, short(t.SuiteCommit))
	} else {
		b.WriteString("No Implement suite run is recorded.\n\n")
	}
	switch {
	case t.AutoCriteria == 0:
		b.WriteString("No (Auto) criterion is recorded.\n\n")
	case len(t.Unproved) == 0:
		b.WriteString("Every (Auto) criterion has a passing test entry.\n\n")
	default:
		for _, u := range t.Unproved {
			entries := "no test-plan entry covers it"
			if len(u.TPIDs) > 0 {
				entries = "no passing test for " + strings.Join(u.TPIDs, ", ")
			}
			fmt.Fprintf(&b, "- %s: %s\n", cell(u.Story+":"+u.Criterion), entries)
		}
		b.WriteString("\n")
	}
	return b.String()
}
