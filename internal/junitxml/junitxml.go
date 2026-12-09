// Package junitxml reads the per-test results of a JUnit XML report: one
// result per test case, identified by its class name and name.
package junitxml

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Test case states.
const (
	Passed  = "passed"
	Failed  = "failed"
	Error   = "error"
	Skipped = "skipped"
)

// MaxMessage bounds the retained failure message of one test case.
const MaxMessage = 300

// Case is the result of one test case.
type Case struct {
	// ID is "classname::name", or the name alone when the class name is empty.
	ID      string
	Status  string
	Message string
}

// ErrNotJUnit means the document has no testsuites or testsuite root element.
var ErrNotJUnit = errors.New("junitxml: the document is not a JUnit XML report")

// ID joins a class name and a test name into the test id.
func ID(classname, name string) string {
	classname, name = strings.TrimSpace(classname), strings.TrimSpace(name)
	if classname == "" {
		return name
	}
	return classname + "::" + name
}

// Parse reads every testcase element of a JUnit XML report, at any depth of
// nested test suites. A case that appears more than once keeps its worst
// state: error, then failed, then passed, then skipped. The result is sorted
// by id. A report with no test case is valid and gives no cases.
func Parse(r io.Reader) ([]Case, error) {
	dec := xml.NewDecoder(r)
	byID := map[string]Case{}
	depth, rooted := 0, false
	var current *Case
	caseDepth := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("junitxml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			name := t.Name.Local
			if depth == 1 {
				if name != "testsuites" && name != "testsuite" {
					return nil, ErrNotJUnit
				}
				rooted = true
			}
			switch {
			case name == "testcase" && current == nil:
				id := ID(attr(t, "classname"), attr(t, "name"))
				if id == "" {
					return nil, errors.New("junitxml: a test case has no name")
				}
				current, caseDepth = &Case{ID: id, Status: Passed}, depth
			case current != nil && depth == caseDepth+1:
				switch name {
				case "failure":
					current.mark(Failed, attr(t, "message"))
				case "error":
					current.mark(Error, attr(t, "message"))
				case "skipped":
					current.mark(Skipped, attr(t, "message"))
				}
			}
		case xml.EndElement:
			if current != nil && depth == caseDepth {
				if old, ok := byID[current.ID]; !ok || rank(current.Status) > rank(old.Status) {
					byID[current.ID] = *current
				}
				current = nil
			}
			depth--
		}
	}
	if !rooted {
		return nil, ErrNotJUnit
	}
	out := make([]Case, 0, len(byID))
	for _, c := range byID {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (c *Case) mark(status, message string) {
	if rank(status) <= rank(c.Status) && c.Status != Passed {
		return
	}
	c.Status = status
	c.Message = clip(strings.Join(strings.Fields(message), " "), MaxMessage)
}

// rank orders states from best to worst for repeated cases.
func rank(status string) int {
	switch status {
	case Skipped:
		return 0
	case Passed:
		return 1
	case Failed:
		return 2
	case Error:
		return 3
	}
	return -1
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
