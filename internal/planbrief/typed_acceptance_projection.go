package planbrief

import (
	"sort"
	"strings"
)

// ProjectTypedAcceptance ticks or unticks the live criterion checkboxes named in
// checked. The tracker body is the source of truth: owner edits to criterion
// text, extra criteria, duplicates and other sections never block. Criteria the
// body no longer lists are returned so the caller can log them.
func ProjectTypedAcceptance(live string, checked map[string]bool) (string, []string) {
	lines := strings.Split(live, "\n")
	found := map[string]bool{}
	active := false
	for i, line := range lines {
		// Graph Plan story bodies head the section with the level-1
		// PlanAcceptanceHeading; earlier typed stories use a level-2 heading.
		// Either section ends at the next level-1 or level-2 heading.
		if strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ") {
			active = line == "## Acceptance Criteria" || line == PlanAcceptanceHeading
			continue
		}
		if !active {
			continue
		}
		text, ok := "", false
		for _, prefix := range []string{"- [ ] ", "- [x] ", "- [X] "} {
			if text, ok = strings.CutPrefix(line, prefix); ok {
				break
			}
		}
		if !ok {
			continue
		}
		id, _, _ := strings.Cut(text, ": ")
		want, known := checked[id]
		if !known {
			continue
		}
		found[id] = true
		lines[i] = markCriterion(line, want)
	}
	var missing []string
	for id := range checked {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return strings.Join(lines, "\n"), missing
}
