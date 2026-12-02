package turn

import (
	"fmt"
	"strings"

	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/store"
)

// The lights of the Validate report headline.
const (
	lightGreen  = "🟢"
	lightYellow = "🟡"
	lightRed    = "🔴"
)

// validateReportTailLines bounds the output lines one failing command shows.
const validateReportTailLines = 8

// validateReportFindingRunes bounds the reviewer text one criterion shows.
const validateReportFindingRunes = 300

// renderValidateReport is the one short report the owner reads: green or red,
// the failing commands with the end of their output, one line per acceptance
// criterion, the code review in one line, and at most one next step that
// changes something. It shows short commits only; no digests or record ids.
// It reads records only, so the same records render the same bytes.
func renderValidateReport(st ValidateState, notice string) string {
	var b strings.Builder
	light, word := lightGreen, "green"
	switch {
	case !st.Assessed:
		light, word = lightYellow, "running"
	case !st.Green:
		light, word = lightRed, "red"
	}
	fmt.Fprintf(&b, "%s **Validate: %s** · commit `%s`\n\n", light, word, report.ShortCommit(st.Commit))
	b.WriteString(validateHeadline(st) + "\n")

	if len(st.Failures) > 0 && st.Suite.Outcome != store.SuitePassed {
		b.WriteString("\n**Failing tests**\n")
		for _, f := range st.Failures {
			line := "- `" + oneLine(f.Command) + "`"
			if f.Exit != nil {
				line += fmt.Sprintf(" exited %d", *f.Exit)
			}
			if r := strings.TrimSpace(f.Reason); r != "" {
				line += ": " + clipRunes(oneLine(r), 200)
			}
			b.WriteString(line + "\n")
			if tail := lastLines(f.OutputTail, validateReportTailLines); tail != "" {
				b.WriteString("  ```\n" + indentLines(tail, "  ") + "\n  ```\n")
			}
		}
	}

	single := len(st.Stories) <= 1
	var criteria, code []ValidateFinding
	for _, f := range st.Findings {
		if f.Criterion {
			criteria = append(criteria, f)
		} else {
			code = append(code, f)
		}
	}
	if len(criteria) > 0 {
		b.WriteString("\n**Acceptance criteria**\n")
		for _, f := range criteria {
			id := f.ID
			if single {
				id = f.Name
			}
			b.WriteString("- " + criterionLine(f, id) + "\n")
		}
	}
	for _, f := range code {
		label := "**Code review**"
		if !single {
			label = "**Code review** (" + f.Story + ")"
		}
		b.WriteString("\n" + label + ": " + codeLine(f) + "\n")
	}

	if d := deliveryLine(st); d != "" {
		b.WriteString("\n**Delivery:** " + d + "\n")
	}
	if n := strings.TrimSpace(notice); n != "" {
		b.WriteString("\n**Your last reply:** " + clipRunes(oneLine(n), 600) + "\n")
	}
	b.WriteString("\n**Next:** " + validateNextStep(st, single) + "\n")
	return b.String()
}

// validateHeadline says in one sentence where the run stands.
func validateHeadline(st ValidateState) string {
	tests := "Tests passed."
	switch st.Suite.Outcome {
	case store.SuiteFailed:
		tests = fmt.Sprintf("Tests failed (%s).", plural(len(st.Failures), "command", "commands"))
	case store.SuiteBlocked:
		tests = "The tests could not run: " + clipRunes(oneLine(firstNonBlank(st.Suite.Reason, st.Reason, "no reason recorded")), 200)
	}
	if !st.Assessed {
		return tests + " The review is still running."
	}
	met, total, owner := 0, 0, 0
	for _, f := range st.Findings {
		if !f.Criterion {
			continue
		}
		total++
		switch f.State {
		case findingSatisfied, findingOwnerPassed:
			met++
		case findingAwaitingCheck, findingNotReviewed:
			owner++
		}
	}
	text := tests
	if total > 0 {
		text += fmt.Sprintf(" %d of %d acceptance criteria met.", met, total)
	}
	if owner > 0 {
		text += fmt.Sprintf(" %s your check.", plural(owner, "needs", "need"))
	}
	return text
}

func criterionLine(f ValidateFinding, id string) string {
	mark, what := "❌", "not met"
	switch f.State {
	case findingSatisfied:
		mark, what = "✅", "met"
	case findingOwnerPassed:
		mark, what = "✅", "you checked it: pass"
	case findingOwnerFailed:
		mark, what = "❌", "you checked it: fail"
	case findingAwaitingCheck:
		mark, what = "❓", "needs your check"
	case findingNotReviewed:
		mark, what = "❓", "not reviewed, check it yourself"
	}
	line := fmt.Sprintf("%s `%s` %s", mark, id, what)
	text := f.Summary
	if f.Verdict != nil && (f.State == findingOwnerPassed || f.State == findingOwnerFailed) {
		text = f.Verdict.Evidence
	}
	if t := strings.TrimSpace(text); t != "" && f.State != findingSatisfied {
		line += ": " + clipRunes(oneLine(t), validateReportFindingRunes)
	}
	return line
}

func codeLine(f ValidateFinding) string {
	switch {
	case f.State == findingNotReviewed:
		return "not reviewed (" + clipRunes(oneLine(f.Summary), 200) + ")"
	case f.State == findingSatisfied:
		return "no problems found."
	case f.Blocking:
		return "❌ " + clipRunes(oneLine(f.Summary), validateReportFindingRunes)
	}
	return "advice only: " + clipRunes(oneLine(f.Summary), validateReportFindingRunes)
}

// validateNextStep is the one step that changes something now.
func validateNextStep(st ValidateState, single bool) string {
	pr := decodeEffectResult(st.Effects.PR)
	switch {
	case st.Reimplementing:
		return "Nothing: the work went back to Implement. Validate runs again when Implement finishes."
	case effectDone(st.Effects.Close):
		return "Nothing. Delivered."
	case mergeConflicted(st.Effects.Merge):
		return fmt.Sprintf("Pull request #%d conflicts with its target branch. Comment `%s`, then `%s`.", pr.Number, ValidateSyncCommand, ValidateStartCommand)
	case !st.Assessed:
		return "Wait; this report updates by itself."
	case st.Green:
		return "Reply `ship` to push, open the pull request, merge and close."
	case st.Suite.Outcome == store.SuiteBlocked:
		return "Fix what stopped the tests, then comment `" + ValidateStartCommand + "`. Or reply `ship` to deliver anyway."
	}
	notReviewed := false
	for _, f := range st.Findings {
		if f.State == findingNotReviewed && !f.Criterion {
			notReviewed = true
		}
	}
	if notReviewed && st.Suite.Outcome == store.SuitePassed {
		return "Comment `" + ValidateStartCommand + "` to run the review again (the passed tests are reused)."
	}
	if st.Reimplement && len(st.implementTargets()) > 0 && !onlyOwnerChecks(st) {
		return "Reply `" + ValidateImplementCommand + "` (optionally with what to change) to send the failures back to Implement. Or reply `ship` to deliver anyway."
	}
	for _, f := range st.Findings {
		if f.State == findingAwaitingCheck || f.State == findingNotReviewed && f.Criterion {
			id := f.ID
			if single {
				id = f.Name
			}
			return fmt.Sprintf("Check `%s` yourself and reply `%s %s pass` (or `fail -- what you saw`). Reply `ship` when you are satisfied.", id, ValidateCheckCommand, id)
		}
	}
	return "Reply `ship` to deliver as it is, or `" + ValidateImplementCommand + " <what to change>`."
}

// onlyOwnerChecks says the suite passed and nothing is open but criteria that
// wait for the owner's own check.
func onlyOwnerChecks(st ValidateState) bool {
	if st.Suite.Outcome != store.SuitePassed {
		return false
	}
	for _, f := range st.Findings {
		if implementBlocks(f) && f.State != findingAwaitingCheck {
			return false
		}
	}
	return true
}

func deliveryLine(st ValidateState) string {
	var parts []string
	pr := decodeEffectResult(st.Effects.PR)
	for _, e := range []struct {
		name   string
		effect *store.ValidateEffect
	}{{"pushed", st.Effects.Push}, {"pull request", st.Effects.PR}, {"merged", st.Effects.Merge}, {"closed", st.Effects.Close}} {
		if e.effect == nil {
			continue
		}
		text := e.name
		if e.name == "pull request" && pr.Number > 0 {
			text = fmt.Sprintf("pull request #%d", pr.Number)
		}
		if e.effect.State != store.EffectSucceeded {
			text += " " + e.effect.State
			if reason := strings.TrimSpace(e.effect.Error); reason != "" {
				text += " (" + clipRunes(oneLine(reason), 160) + ")"
			}
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " · ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// lastLines keeps the last n non-empty lines of text, each clipped.
func lastLines(text string, n int) string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		if l = strings.TrimRight(l, " \t\r"); strings.TrimSpace(l) != "" {
			lines = append(lines, clipRunes(strings.ReplaceAll(l, "```", "'''"), 200))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func indentLines(text, prefix string) string {
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}

// oneLine keeps an agent sentence on one Markdown line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
