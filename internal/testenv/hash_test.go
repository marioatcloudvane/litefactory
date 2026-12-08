package testenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustHash(t *testing.T, dir, repo, state string) string {
	t.Helper()
	f, err := LoadStateFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := f.State(state)
	if err != nil {
		t.Fatal(err)
	}
	h, err := StateHash(dir, repo, f, st)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestStateHashStableAndSensitive(t *testing.T) {
	dir := writeRepo(t, validFiles(validStateFile))
	base := mustHash(t, dir, "github:o/r", "fresh")
	if len(base) != 64 {
		t.Fatalf("hash %q is not sha256 hex", base)
	}
	if again := mustHash(t, dir, "github:o/r", "fresh"); again != base {
		t.Fatalf("hash changed without input change: %s != %s", again, base)
	}
	if mustHash(t, dir, "github:o/other", "fresh") == base {
		t.Fatal("repo key not hashed")
	}
	if mustHash(t, dir, "github:o/r", "empty") == base {
		t.Fatal("state name not hashed")
	}

	edits := map[string]string{
		"migration":      "db/migrations/001.sql",
		"new migration":  "db/migrations/002.sql",
		"auth config":    "config/auth.yaml",
		"declared input": "seeds/fresh.sh",
	}
	for name, file := range edits {
		t.Run(name, func(t *testing.T) {
			dir := writeRepo(t, validFiles(validStateFile))
			before := mustHash(t, dir, "github:o/r", "fresh")
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(file)), []byte("changed"), 0o644); err != nil {
				t.Fatal(err)
			}
			if after := mustHash(t, dir, "github:o/r", "fresh"); after == before {
				t.Fatalf("editing %s did not change the hash", file)
			}
		})
	}

	t.Run("seed command", func(t *testing.T) {
		dir := writeRepo(t, validFiles(strings.Replace(validStateFile, "sh seeds/fresh.sh", "sh  seeds/fresh.sh", 1)))
		if mustHash(t, dir, "github:o/r", "fresh") == base {
			t.Fatal("seed command not hashed")
		}
	})

	t.Run("undeclared file", func(t *testing.T) {
		dir := writeRepo(t, validFiles(validStateFile))
		before := mustHash(t, dir, "github:o/r", "fresh")
		if err := os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if after := mustHash(t, dir, "github:o/r", "fresh"); after != before {
			t.Fatal("an undeclared file changed the hash")
		}
	})
}

func TestStateHashFraming(t *testing.T) {
	// Moving bytes between a file's name and its contents must change the hash.
	sf := "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [in]\n"
	one := writeRepo(t, map[string]string{StateFilePath: sf, "in/ab": "c"})
	two := writeRepo(t, map[string]string{StateFilePath: sf, "in/a": "bc"})
	if mustHash(t, one, "r", "a") == mustHash(t, two, "r", "a") {
		t.Fatal("path and content boundaries collide")
	}
}

func TestTemplateName(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got, want := TemplateName("fresh", hash), TemplatePrefix+"fresh_0123456789abcdef"; got != want {
		t.Fatalf("TemplateName = %q, want %q", got, want)
	}
}
