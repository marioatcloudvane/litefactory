package codex

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/agent"
)

func judgeEvidenceDir(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	operatorHome, err := os.MkdirTemp(cwd, ".judge-operator-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(operatorHome) })
	// Tests run with private deny roots they own, even when an outer check
	// sandbox refuses metadata reads in the real operator's home.
	t.Setenv("HOME", operatorHome)
	dir, err := os.MkdirTemp(cwd, ".judge-evidence-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJudgeFilesystemRejectsOverlappingRoots(t *testing.T) {
	safe := judgeEvidenceDir(t)
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(safe, "temp-alias")
	if err = os.Symlink(temp, alias); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(safe, "dangling")
	if err := os.Symlink(filepath.Join(temp, "missing-judge-target"), broken); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{temp, filepath.Join(temp, "nested"), filepath.Dir(temp), alias, filepath.Join(alias, "nested"), broken, filepath.Join(broken, "nested"), "/", safe + "/../" + filepath.Base(safe)} {
		t.Run(root, func(t *testing.T) {
			_, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: root}})
			if !errors.Is(err, agent.ErrInvalidRequest) {
				t.Fatalf("unsafe read %q: %v", root, err)
			}
		})
	}
}

func TestJudgeFilesystemCanonicalizesAliasesAndKeepsComponentBoundaries(t *testing.T) {
	safe := judgeEvidenceDir(t)
	target := filepath.Join(safe, "evidence")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(safe, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	factory := filepath.Join(safe, "factory")
	sibling := factory + "-advisory"
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	table, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: alias, ReadableDirectories: []string{sibling}}}, factory)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table, mcpQuote(target)+`="read"`) || strings.Contains(table, mcpQuote(alias)+`="read"`) {
		t.Fatalf("alias was not canonicalized: %s", table)
	}
	for _, root := range []string{factory, safe} {
		if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: root}}, factory); err == nil {
			t.Fatalf("factory state exposed through %s", root)
		}
	}
}

func TestValidateAdvisoryWorkspaceRejectsUnsafeLayouts(t *testing.T) {
	safe := judgeEvidenceDir(t)
	factory := filepath.Join(safe, "factory")
	if err := ValidateAdvisoryWorkspace(factory, factory+"-advisory"); err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(safe, "alias")
	if err = os.Symlink(temp, alias); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{factory, filepath.Join(factory, "advisory"), safe, filepath.Join(temp, "advisory"), filepath.Join(alias, "new", "advisory"), home, filepath.Join(home, ".ssh", "advisory"), "/run/lf-advisory", "/etc/lf-advisory", "/"} {
		t.Run(parent, func(t *testing.T) {
			if err := ValidateAdvisoryWorkspace(factory, parent); err == nil {
				t.Fatalf("unsafe workspace %s accepted", parent)
			}
		})
	}
	t.Run("temp_alias_covers_evidence", func(t *testing.T) {
		t.Setenv("TMPDIR", safe)
		if err := ValidateAdvisoryWorkspace(factory, factory+"-advisory"); err == nil {
			t.Fatal("workspace beneath configured TMPDIR accepted")
		}
	})
}

// The judge transport skips oversized lines; the bundled-model probe must
// still refuse a catalogue it could not read whole, even when the remaining
// lines alone form a valid catalogue (#1181).
func TestJudgeBundledModelRefusesOversizedCatalogue(t *testing.T) {
	runner, request, _ := newOversizedCodexFixture(t, "head -c 1100000 /dev/zero | tr '\\0' x; printf '\\n'; "+smallCodexCatalogue)
	_, err := runner.judgeBundledModel(t.Context(), request, []string{"PATH=/usr/bin:/bin"})
	if !errors.Is(err, agent.ErrJudgeIsolationUnverified) {
		t.Fatalf("oversized catalogue accepted: %v", err)
	}
}

func TestJudgeFilesystemRejectsCaseAliasedProtectedRoots(t *testing.T) {
	safe := judgeEvidenceDir(t)
	protected := filepath.Join(safe, "ProtectedFactory")
	if err := os.Mkdir(protected, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(safe, "pROTECTEDfACTORY")
	original, err := os.Stat(protected)
	if err != nil {
		t.Fatal(err)
	}
	aliased, err := os.Stat(alias)
	if err != nil || !os.SameFile(original, aliased) {
		t.Skip("filesystem does not support case-insensitive path aliases")
	}
	for _, root := range []string{alias, filepath.Join(alias, "missing", "evidence")} {
		if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: root}}, protected); !errors.Is(err, agent.ErrInvalidRequest) {
			t.Fatalf("case alias read %q: %v", root, err)
		}
		if err := ValidateAdvisoryWorkspace(protected, root); err == nil {
			t.Fatalf("case alias workspace %q accepted", root)
		}
	}
	// Check the other containment direction too: a case-aliased ancestor
	// grant must not expose a protected descendant.
	if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: safe}}, filepath.Join(alias, "private")); !errors.Is(err, agent.ErrInvalidRequest) {
		t.Fatalf("case alias protected descendant: %v", err)
	}
	if err := ValidateAdvisoryWorkspace(protected, alias+"-advisory"); err != nil {
		t.Fatalf("component sibling rejected: %v", err)
	}
	// Private-home denies use the same physical comparison, rather than
	// treating spelling variants as a new directory.
	t.Setenv("HOME", safe)
	ssh := filepath.Join(safe, ".SSH")
	if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: filepath.Join(ssh, "missing")}}); !errors.Is(err, agent.ErrInvalidRequest) {
		t.Fatalf("not-yet-created private HOME case alias: %v", err)
	}
	if err := os.Mkdir(ssh, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: filepath.Join(ssh, "missing")}}); !errors.Is(err, agent.ErrInvalidRequest) {
		t.Fatalf("private HOME case alias: %v", err)
	}
	tempAlias := strings.ToUpper(filepath.Clean(os.TempDir()))
	tempInfo, tempErr := os.Stat(tempAlias)
	originalTemp, originalErr := os.Stat(os.TempDir())
	if tempErr == nil && originalErr == nil && os.SameFile(tempInfo, originalTemp) {
		if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: filepath.Join(tempAlias, "missing", "evidence")}}); !errors.Is(err, agent.ErrInvalidRequest) {
			t.Fatalf("temporary-root case alias: %v", err)
		}
	}
}

func TestJudgeFilesystemRejectsMissingProtectedCaseSuffix(t *testing.T) {
	safe := judgeEvidenceDir(t)
	protected := filepath.Join(safe, "missing-private")
	alias := filepath.Join(safe, "MISSING-PRIVATE", "nested")
	if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: alias}}, protected); !errors.Is(err, agent.ErrInvalidRequest) {
		t.Fatalf("missing protected suffix case alias: %v", err)
	}
	if _, err := judgeFilesystem(agent.JudgeRequest{Invocation: agent.DoctorRequest{WorkingDirectory: alias + "-sibling"}}, protected+"-other"); err != nil {
		t.Fatalf("distinct missing components rejected: %v", err)
	}
}
