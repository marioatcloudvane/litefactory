// Command test-summary streams a test command and repeats its first failure at
// the end, where bounded check-output tails can retain the diagnosis.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
)

const diagnosticLimit = 2300
const pendingLineLimit = 4096

type failureOutput struct {
	mu               sync.Mutex
	destination      io.Writer
	line             []byte
	lineTruncated    bool
	name             string
	diagnostic       []byte
	truncated        bool
	finished         bool
	provisionalBuild bool
	buildPackage     string
}

func (w *failureOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.destination.Write(p)
	for _, b := range p[:n] {
		if b == '\n' {
			w.observe(string(w.line))
			w.line = w.line[:0]
			w.lineTruncated = false
			continue
		}
		if len(w.line) < pendingLineLimit {
			w.line = append(w.line, b)
		} else {
			w.lineTruncated = true
		}
	}
	return n, err
}

func (w *failureOutput) observe(line string) {
	if w.finished {
		return
	}
	fields := strings.Fields(line)
	failedPackage := len(fields) > 0 && fields[0] == "FAIL"
	passedPackage := len(fields) > 1 && (fields[0] == "ok" || fields[0] == "?")
	namedFailure := strings.HasPrefix(line, "--- FAIL: ") || strings.HasPrefix(line, "panic:") || strings.HasPrefix(line, "fatal error:")
	buildHeader := strings.HasPrefix(line, "# ")
	if w.provisionalBuild {
		switch {
		case passedPackage && fields[1] == w.buildPackage:
			w.resetCandidate()
			return
		case namedFailure || buildHeader:
			w.resetCandidate()
		case failedPackage && (len(fields) == 1 || fields[1] == w.buildPackage):
			w.provisionalBuild = false
			w.finished = true
			return
		}
	}
	if w.name != "" && (namedFailure || buildHeader) {
		w.finished = true
		return
	}
	if w.name == "" {
		switch {
		case strings.HasPrefix(line, "--- FAIL: "):
			w.name = strings.TrimPrefix(line, "--- FAIL: ")
		case strings.HasPrefix(line, "panic:"), strings.HasPrefix(line, "fatal error:"):
			w.name = line
		case buildHeader:
			w.name = "build " + strings.TrimPrefix(line, "# ")
			w.provisionalBuild = true
			if len(fields) > 1 {
				w.buildPackage = fields[1]
			}
		default:
			return
		}
	}
	if failedPackage || passedPackage {
		if !w.provisionalBuild {
			w.finished = true
		}
		return
	}
	remaining := diagnosticLimit - len(w.diagnostic)
	raw := []byte(line + "\n")
	if len(raw) > remaining {
		raw = raw[:remaining]
		w.truncated = true
	}
	w.diagnostic = append(w.diagnostic, raw...)
	if w.lineTruncated {
		w.truncated = true
	}
}

func (w *failureOutput) resetCandidate() {
	w.name = ""
	w.diagnostic = w.diagnostic[:0]
	w.truncated = false
	w.provisionalBuild = false
	w.buildPackage = ""
}

func (w *failureOutput) replay() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.line) > 0 {
		w.observe(string(w.line))
	}
	if w.name == "" || w.provisionalBuild {
		return nil
	}
	if _, err := fmt.Fprint(w.destination, "\nFirst test-command failure (repeated):\n", string(w.diagnostic)); err != nil {
		return err
	}
	if w.truncated {
		if _, err := fmt.Fprintln(w.destination, "[first failure diagnostic truncated]"); err != nil {
			return err
		}
	}
	// Keep the identity last as well, even when a diagnostic exceeds the tail.
	name := w.name
	if len(name) > 300 {
		name = name[:300] + " [name truncated]"
	}
	_, err := fmt.Fprintln(w.destination, "First failure:", name)
	return err
}

func run(ctx context.Context, args []string, out io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(out, "test-summary: missing command")
		return 2
	}
	output := &failureOutput{destination: out}
	//nolint:gosec // Standalone operator tool forwards a trusted Makefile command as argv, never shell source.
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Stdout, command.Stderr = output, output
	command.Stdin = os.Stdin
	err := command.Run()
	if err == nil {
		return 0
	}
	if replayErr := output.replay(); replayErr != nil {
		_, _ = fmt.Fprintln(out, "test-summary: failure replay:", replayErr)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	_, _ = fmt.Fprintln(out, "test-summary: command could not start:", err)
	return 127
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM) //nolint:forbidigo // Standalone test-command entry point owns its root context.
	status := run(ctx, os.Args[1:], os.Stdout)
	stop()
	os.Exit(status)
}
