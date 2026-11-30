package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestFailureReplayKeepsFirstAssertionAfterLaterOutput(t *testing.T) {
	const diagnostic = "--- FAIL: TestPinnedEvidence (0.01s)\n    evidence_test.go:42: expected pinned commit abc123, got def456\n        full assertion continuation\n"
	noisy := diagnostic + "--- FAIL: TestLater (0.01s)\n    later_test.go:9: different failure\nFAIL\texample.test/first\t0.1s\n" + strings.Repeat("ok  \texample.test/later\t0.1s\n", 2000)
	var output bytes.Buffer
	capture := &failureOutput{destination: &output}
	// Exercise arbitrary Write boundaries, including split failure prefixes.
	for start := 0; start < len(noisy); start += 7 {
		end := min(start+7, len(noisy))
		if _, err := capture.Write([]byte(noisy[start:end])); err != nil {
			t.Fatal(err)
		}
	}
	if err := capture.replay(); err != nil {
		t.Fatal(err)
	}
	actual := output.String()
	if !strings.HasPrefix(actual, noisy) {
		t.Fatal("original output was changed or withheld")
	}
	tail := actual[max(0, len(actual)-3000):]
	if !strings.Contains(tail, diagnostic) || !strings.Contains(tail, "First failure: TestPinnedEvidence") {
		t.Fatalf("first full assertion missing from final tail: %s", tail)
	}
	if strings.Contains(tail, "different failure") || strings.Contains(tail, "truncated") {
		t.Fatalf("later failure changed first diagnostic: %s", tail)
	}
}

func TestFailureReplayBoundsOversizedLine(t *testing.T) {
	var output bytes.Buffer
	capture := &failureOutput{destination: &output}
	raw := "--- FAIL: TestLarge (0.01s)\n    assertion: " + strings.Repeat("x", 100000) + "\nFAIL\n"
	if _, err := capture.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	originalSize := output.Len()
	if err := capture.replay(); err != nil {
		t.Fatal(err)
	}
	replay := output.String()[originalSize:]
	if len(replay) >= 3000 || !strings.Contains(replay, "diagnostic truncated") || !strings.HasSuffix(replay, "First failure: TestLarge (0.01s)\n") {
		t.Fatalf("oversized failure recap lost bound, truncation or identity: %q", replay)
	}
	if cap(capture.line) > pendingLineLimit*2 {
		t.Fatalf("pending line grew without bound: %d", cap(capture.line))
	}
}

func TestCommandFailureStatusAndFallbacks(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LF_TEST_SUMMARY_CHILD", "1")
	for _, tc := range []struct {
		mode      string
		want      int
		diagnosis string
	}{
		{"test", 3, "wanted pinned evidence"},
		{"build", 2, "undefined: missingSymbol"},
		{"panic", 1, "panic: broken fixture"},
		{"pass", 0, ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var output bytes.Buffer
			status := run(t.Context(), []string{executable, "-test.run=^TestSummaryChildProcess$", "--", tc.mode}, &output)
			if status != tc.want {
				t.Fatalf("status=%d, want %d: %s", status, tc.want, &output)
			}
			if tc.want == 0 {
				if strings.Contains(output.String(), "First failure:") {
					t.Fatal("passing command gained failure summary")
				}
				return
			}
			tail := output.String()[max(0, output.Len()-3000):]
			if !strings.Contains(tail, tc.diagnosis) || !strings.Contains(tail, "First failure:") {
				t.Fatalf("missing failure recap: %s", tail)
			}
		})
	}
	t.Run("unavailable", func(t *testing.T) {
		if status := run(t.Context(), []string{"/definitely-missing-test-command"}, io.Discard); status != 127 {
			t.Fatalf("status=%d", status)
		}
	})
}

func TestSummaryChildProcess(t *testing.T) {
	if os.Getenv("LF_TEST_SUMMARY_CHILD") != "1" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	status := 0
	switch mode {
	case "test":
		_, _ = fmt.Fprint(os.Stdout, "--- FAIL: TestFixture (0.01s)\n    fixture_test.go:1: wanted pinned evidence\nFAIL\n")
		status = 3
	case "build":
		_, _ = fmt.Fprint(os.Stderr, "# example.test/broken\nfixture.go:12: undefined: missingSymbol\nFAIL\texample.test/broken [build failed]\n")
		status = 2
	case "panic":
		_, _ = fmt.Fprint(os.Stdout, "panic: broken fixture\n\ngoroutine 1 [running]:\nfixture.go:12\nFAIL\n")
		status = 1
	case "pass":
		_, _ = fmt.Fprint(os.Stdout, "ok  \texample.test/pass\t0.1s\n")
	default:
		os.Exit(4)
	}
	_, _ = fmt.Fprint(os.Stdout, strings.Repeat("ok  \texample.test/later\t0.1s\n", 2000))
	os.Exit(status)
}

func TestFailureReplayIgnoresBenignBuildWarning(t *testing.T) {
	const warning = "# example.test/warning [example.test/warning.test]\nwarning: deprecated native declaration\n"
	const failure = "--- FAIL: TestRealFailure (0.01s)\n    real_test.go:11: expected evidence to remain pinned\nFAIL\texample.test/failure\t0.1s\n"
	for _, passedSummary := range []string{"ok  \texample.test/warning\t0.1s\n", ""} {
		t.Run(passedSummary, func(t *testing.T) {
			var output bytes.Buffer
			capture := &failureOutput{destination: &output}
			original := warning + passedSummary + failure + strings.Repeat("ok  \texample.test/later\t0.1s\n", 2000)
			if _, err := capture.Write([]byte(original)); err != nil {
				t.Fatal(err)
			}
			offset := output.Len()
			if err := capture.replay(); err != nil {
				t.Fatal(err)
			}
			replay := output.String()[offset:]
			if !strings.Contains(replay, "expected evidence to remain pinned") || !strings.Contains(replay, "First failure: TestRealFailure") || strings.Contains(replay, "deprecated") {
				t.Fatalf("warning hid real failure: %s", replay)
			}
		})
	}
}
