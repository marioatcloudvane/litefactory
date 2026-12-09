// Package testscope classifies repository paths for test-first Implement: test
// files, the files that hold named test states, and pipeline files. The factory
// uses it to refuse a story worker's change to a test or state file and a test
// engineer's change to product code. It reads paths only, never file contents.
package testscope

import (
	"path"
	"regexp"
	"strings"
)

// testFilePattern recognizes a test file by its name across common stacks.
var testFilePattern = regexp.MustCompile(`(?i)(_test\.go|(^|/)test_[^/]*\.py|_test\.py|\.(test|spec)\.[a-z]+|(^|/)(tests?|__tests__)/|(^|/)[A-Za-z0-9]*Tests?\.(java|kt|cs)$)`)

// IsTestPath reports whether p, a slash-separated repository path, is a test file.
func IsTestPath(p string) bool {
	return testFilePattern.MatchString(clean(p))
}

// IsStatePath reports whether p holds or seeds a named test state: anything under
// .litefactory/, a conftest.py, anything under a seeds directory, and Docker
// Compose files.
func IsStatePath(p string) bool {
	p = clean(p)
	base := path.Base(p)
	switch {
	case p == ".litefactory" || strings.HasPrefix(p, ".litefactory/"):
		return true
	case base == "conftest.py":
		return true
	case strings.HasPrefix(p, "seeds/") || strings.Contains(p, "/seeds/"):
		return true
	}
	return composeFile(base, "docker-compose") || composeFile(base, "compose")
}

// composeFile reports whether base is prefix followed by anything and a .yml or
// .yaml extension.
func composeFile(base, prefix string) bool {
	if !strings.HasPrefix(base, prefix) {
		return false
	}
	return strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")
}

// IsPipelinePath reports whether p is a CI pipeline file: a GitHub workflow or
// the GitLab CI file. A Makefile is product code, not pipeline.
func IsPipelinePath(p string) bool {
	p = clean(p)
	return strings.HasPrefix(p, ".github/workflows/") || p == ".gitlab-ci.yml"
}

// WorkerDenied reports whether a story worker may not change p: a test or state file.
func WorkerDenied(p string) bool {
	return IsTestPath(p) || IsStatePath(p)
}

// EngineerAllowed reports whether the test engineer may change p: a test, state
// or pipeline file, or anything under .aiteam/.
func EngineerAllowed(p string) bool {
	return IsTestPath(p) || IsStatePath(p) || IsPipelinePath(p) || strings.HasPrefix(clean(p), ".aiteam/")
}

// TPToken is the lower-case test-name token of a test-plan id: "TP-010" gives
// "tp_010". An id that is not of the form TP-<digits> gives "".
func TPToken(id string) string {
	id = strings.TrimSpace(id)
	if len(id) < 4 || !strings.EqualFold(id[:3], "TP-") {
		return ""
	}
	digits := id[3:]
	for _, r := range digits {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return "tp_" + digits
}

// TPSelector joins the tokens of ids into one selection expression, for example
// "tp_010 or tp_011". Invalid and repeated ids are left out; no valid id gives "".
func TPSelector(ids []string) string {
	seen := map[string]bool{}
	var tokens []string
	for _, id := range ids {
		if t := TPToken(id); t != "" && !seen[t] {
			seen[t] = true
			tokens = append(tokens, t)
		}
	}
	return strings.Join(tokens, " or ")
}

// clean makes p a slash-separated relative path without a leading "./" or "/".
func clean(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	return strings.TrimLeft(p, "/")
}

// planLine matches a test-plan line of an approved story body: a line that
// starts with a TP id, optionally behind a list marker, bold or table bar.
var planLine = regexp.MustCompile(`^[\s>*|-]*\**(TP-[0-9]+)\b`)

// StoryTPIDs lists, once each and in order, the TP ids of the lines of an
// approved story body that start with one.
func StoryTPIDs(body string) []string {
	seen := map[string]bool{}
	var ids []string
	for _, line := range strings.Split(body, "\n") {
		m := planLine.FindStringSubmatch(line)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		ids = append(ids, m[1])
	}
	return ids
}
