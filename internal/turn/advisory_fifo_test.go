package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/brainstorm"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/taskdiscussion"
)

// A named pipe must be rejected before its open can wait for a writer. Recovery
// runs while holding discovery.lock, so one pipe could otherwise stall every
// subsequent advisory invocation, even after its context expires.
func TestAdvisoryRecoveryRejectsFIFOWithoutBlockingOpeners(t *testing.T) {
	paths := advisoryTestPaths(t)
	initial := advisoryLifecycleOpen(t, paths, "judge", nil)
	parent := filepath.Dir(initial.root)
	if err := initial.close(t.Context()); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "judge-987654321")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, advisoryMetadataName)
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	original, err := os.Lstat(fifo)
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&diagnostics, nil))

	// A bounded rendezvous also makes the regression safe against the old
	// blocking implementation: on timeout, supply a writer to release its open.
	bounded := func(t *testing.T, run func() error) {
		t.Helper()
		completed := make(chan error, 1)
		// One operation at a time; completion or the FIFO release below joins it.
		go func() { completed <- run() }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case err := <-completed:
			if err != nil {
				t.Fatal(err)
			}
		case <-timer.C:
			// O_RDWR|O_NONBLOCK establishes a writer without itself waiting. Keep it
			// open until the old reader finishes its regular-file check and returns.
			release, releaseErr := os.OpenFile(fifo, os.O_RDWR|syscall.O_NONBLOCK, 0)
			if releaseErr != nil {
				t.Fatalf("discovery blocked and FIFO could not be released: %v", releaseErr)
			}
			defer release.Close()
			recoveryTimer := time.NewTimer(5 * time.Second)
			defer recoveryTimer.Stop()
			select {
			case <-completed:
				t.Fatal("advisory discovery blocked opening FIFO metadata until a writer appeared")
			case <-recoveryTimer.C:
				t.Fatal("advisory discovery did not return after releasing FIFO")
			}
		}
	}
	assertUntouched := func(t *testing.T) {
		t.Helper()
		current, statErr := os.Lstat(fifo)
		if statErr != nil || !os.SameFile(original, current) || current.Mode()&os.ModeNamedPipe == 0 || current.Mode().Perm() != 0600 {
			t.Fatalf("FIFO metadata was changed: %v %v", current, statErr)
		}
		entries, readErr := os.ReadDir(root)
		if readErr != nil || len(entries) != 1 || entries[0].Name() != advisoryMetadataName {
			t.Fatalf("unsafe run directory was changed: %v %v", entries, readErr)
		}
		if !strings.Contains(diagnostics.String(), root) || !strings.Contains(diagnostics.String(), "recovery skipped") {
			t.Fatalf("FIFO rejection diagnostic missing: %s", diagnostics.String())
		}
	}
	t.Run("discovery", func(t *testing.T) {
		bounded(t, func() error {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			sweepAdvisoryWorkspaces(ctx, parent, nil, logger, time.Now())
			return nil
		})
		assertUntouched(t)
	})
	binary, err := git.Resolve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	repo := gittest.New(t)
	for _, kind := range []string{"judge", "task-advisory", "brainstorm-scan"} {
		t.Run(kind, func(t *testing.T) {
			bounded(t, func() error {
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				var workspace *judgeWorkspace
				var openErr error
				switch kind {
				case "judge":
					service := &JudgeService{Paths: paths, Git: binary, Logger: logger}
					workspace, openErr = service.openJudgeWorkspace(ctx, store.JudgeRequest{}, judgeContext{})
				case "task-advisory":
					runner := &TaskAdvisoryRunner{Paths: paths, Git: binary, Logger: logger}
					workspace, openErr = runner.openTaskAdvisoryWorkspace(ctx, taskdiscussion.RunRequest{Context: json.RawMessage(`[]`)}, TaskAdvisoryGuidance{})
				case "brainstorm-scan":
					runner := &BrainstormScanRunner{Paths: paths, Git: binary, Logger: logger}
					scan, scanErr := runner.openWorkspace(ctx, store.Repo{Path: repo.Dir, BaseBranch: repo.Branch()}, brainstorm.RunRequest{ContextFiles: map[string][]byte{"index.json": []byte(`{}`)}})
					openErr = scanErr
					if scan != nil {
						workspace = scan.judgeWorkspace
					}
				}
				if openErr != nil {
					return openErr
				}
				return workspace.close(context.Background())
			})
			assertUntouched(t)
		})
	}
}
