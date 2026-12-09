package testenv

import (
	"fmt"
	"sort"
	"strings"
)

// CollectedTest is one test found by a test runner's collection, with the
// named state it declares; State is empty when the test declares none.
type CollectedTest struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// Resolved is the state one collected test runs in. Legacy marks an
// undeclared test running in the legacy state before adoption; its State is
// empty when the repository has no legacy state, so it runs as before.
type Resolved struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Legacy bool   `json:"legacy"`
}

// CollectResult is the outcome of [Collect].
type CollectResult struct {
	Tests    []Resolved `json:"tests"`
	Warnings []string   `json:"warnings"`
}

// CollectError reports collected tests the state file does not allow:
// undeclared tests after adoption and tests declaring an unknown state.
type CollectError struct {
	// Undeclared lists, sorted, the ids of tests that declare no state.
	Undeclared []string
	// Unknown maps, by test id, the unknown state each test declares.
	Unknown map[string]string
	// Suggested is the state named in the fix for undeclared tests.
	Suggested string
}

func (e *CollectError) Error() string {
	var lines []string
	for _, id := range e.Undeclared {
		lines = append(lines, fmt.Sprintf("test %s declares no named state; add @pytest.mark.state(%q)", id, e.Suggested))
	}
	ids := make([]string, 0, len(e.Unknown))
	for id := range e.Unknown {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		lines = append(lines, fmt.Sprintf("test %s declares unknown state %q", id, e.Unknown[id]))
	}
	return strings.Join(lines, "\n")
}

// Collect resolves the state each collected test runs in. f is nil when the
// repository has no state file, which counts as not adopted.
//
// Before adoption an undeclared test runs in the legacy state with a warning
// naming it. After adoption every undeclared test is an error that names it.
// A test declaring a state the file does not hold is always an error.
func Collect(f *StateFile, tests []CollectedTest) (CollectResult, error) {
	adopted := f != nil && f.Adopted
	legacy := f.LegacyState()
	res := CollectResult{Tests: make([]Resolved, 0, len(tests)), Warnings: []string{}}
	cerr := &CollectError{Unknown: map[string]string{}, Suggested: legacy}
	if cerr.Suggested == "" {
		cerr.Suggested = DefaultLegacyState
	}
	for _, t := range tests {
		switch {
		case t.State == "" && adopted:
			cerr.Undeclared = append(cerr.Undeclared, t.ID)
		case t.State == "":
			res.Tests = append(res.Tests, Resolved{ID: t.ID, State: legacy, Legacy: true})
			res.Warnings = append(res.Warnings, legacyWarning(t.ID, legacy))
		case f == nil:
			cerr.Unknown[t.ID] = t.State
		default:
			if _, ok := f.States[t.State]; !ok {
				cerr.Unknown[t.ID] = t.State
				continue
			}
			res.Tests = append(res.Tests, Resolved{ID: t.ID, State: t.State})
		}
	}
	if len(cerr.Undeclared) > 0 || len(cerr.Unknown) > 0 {
		sort.Strings(cerr.Undeclared)
		return CollectResult{}, cerr
	}
	return res, nil
}

func legacyWarning(id, legacy string) string {
	if legacy == "" {
		return fmt.Sprintf("test %s declares no named state; it runs as before, without a state copy", id)
	}
	return fmt.Sprintf("test %s declares no named state; it runs in the legacy state %q", id, legacy)
}
