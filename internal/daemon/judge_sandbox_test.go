package daemon_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudvane/litefactory/internal/codex"
)

// This reproduces an inaccessible private-root alias using ordinary filesystem
// permissions. It does not claim to execute or certify a native sandbox.
func TestJudgeAmbiguousPublicationWithUnreadablePrivateRoot(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(cwd, ".advisory-private-home-")
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(root, "inaccessible")
	t.Cleanup(func() {
		if err := os.Chmod(blocked, 0700); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
		}
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	home := filepath.Join(root, "home")
	private := filepath.Join(blocked, "state")
	if err = os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(private, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(home, ".litefactory")
	if err = os.Symlink(private, alias); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(blocked, 0000); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(private); !errors.Is(err, os.ErrPermission) {
		if err == nil {
			t.Skip("UNVERIFIED: process can traverse mode-000 private parent; permission-denial reproduction unavailable")
		}
		t.Fatalf("private-root denial precondition: %v", err)
	}
	if _, err = filepath.EvalSymlinks(alias); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("private alias must fail canonicalization with permission denial: %v", err)
	}
	t.Setenv("HOME", home)
	if err = codex.ValidateAdvisoryWorkspace(filepath.Join(root, "factory"), filepath.Join(root, "factory-advisory")); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("production workspace validation must refuse unreadable private roots: %v", err)
	}
	t.Log("controlled filesystem-denial reproduction: private HOME/.litefactory alias cannot be canonicalized; no native sandbox was launched")
	TestJudgeAmbiguousPublicationRemainsPendingWithoutRerun(t)
	if _, err = os.Lstat(private); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("private root became readable during advisory fixture execution: %v", err)
	}
}
