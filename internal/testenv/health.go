package testenv

import (
	"context"
	"fmt"
	"strings"
)

// HealthFailure is the first health check that failed on a copy.
type HealthFailure struct {
	Check  string
	Output string // redacted
}

// checkHealth runs st's health checks in order against the copy d describes
// and returns the first failure, or nil when all pass.
func (s *Service) checkHealth(ctx context.Context, st State, hash string, d *Descriptor) *HealthFailure {
	env := append(d.Env(), stateEnv(st, hash)...)
	for _, hc := range st.Health {
		out, err := runCommand(ctx, s.opts.RepoDir, hc.Run, env, s.opts.CommandTimeout)
		if err == nil {
			continue
		}
		text := strings.TrimRight(string(out), "\n")
		if text != "" {
			text += "\n"
		}
		text += err.Error()
		return &HealthFailure{Check: hc.Name, Output: redact(text, st.Tokens)}
	}
	return nil
}

// RepairError reports that a state's template still failed a health check
// after one rebuild. The template, not product code, needs repair.
type RepairError struct {
	State    string
	Template string
	Check    string
	Output   string // redacted
}

func (e *RepairError) Error() string {
	return fmt.Sprintf("testenv: template repair needed: state %q failed health check %q after one rebuild", e.State, e.Check)
}

// reportTailLines bounds the output tail shown in a repair report.
const reportTailLines = 40

// Report returns a plain template-repair report for the test engineer.
func (e *RepairError) Report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Template repair needed for state %q.\n", e.State)
	fmt.Fprintf(&b, "Health check %q failed on a fresh copy of template %s, and again after one rebuild.\n", e.Check, e.Template)
	b.WriteString("The state's template (seed, inputs or health check) needs repair, not product code. No copy was handed out.\n")
	if tail := outputTail(e.Output, reportTailLines); tail != "" {
		b.WriteString("\nOutput (last lines):\n")
		b.WriteString(tail)
		b.WriteString("\n")
	}
	return b.String()
}

// outputTail returns the last n lines of text.
func outputTail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
