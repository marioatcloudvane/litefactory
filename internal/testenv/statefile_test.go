package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeRepo creates a checkout in a temp dir with the given files and
// returns its path.
func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const validStateFile = `version: 1
migrations: db/migrations
auth_config: config/auth.yaml
states:
  fresh:
    seed: "sh seeds/fresh.sh"
    inputs: [seeds/fresh.sh]
    health:
      - name: admin-present
        run: "true"
    app:
      start: "sh app.sh"
    tokens:
      owner: "test-only-token"
  empty:
    seed: "true"
    inputs: [seeds]
`

func validFiles(stateFile string) map[string]string {
	return map[string]string{
		StateFilePath:           stateFile,
		"db/migrations/001.sql": "create table a (id int);",
		"config/auth.yaml":      "issuer: test",
		"seeds/fresh.sh":        "echo seed",
	}
}

func TestStateFileLoadValid(t *testing.T) {
	dir := writeRepo(t, validFiles(validStateFile))
	f, err := LoadStateFile(dir)
	if err != nil {
		t.Fatalf("LoadStateFile: %v", err)
	}
	st, err := f.State("fresh")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "fresh" || st.Seed != "sh seeds/fresh.sh" || len(st.Inputs) != 1 {
		t.Fatalf("state = %+v", st)
	}
	if st.App == nil || st.App.Start != "sh app.sh" || st.Tokens["owner"] != "test-only-token" {
		t.Fatalf("app/tokens = %+v %v", st.App, st.Tokens)
	}
	if f.Migrations != "db/migrations" || f.AuthConfig != "config/auth.yaml" {
		t.Fatalf("file = %+v", f)
	}
	if _, err := f.State("missing"); err == nil {
		t.Fatal("unknown state accepted")
	}
}

func TestStateFileNoInputs(t *testing.T) {
	sf := "version: 1\nstates:\n  fresh:\n    seed: \"true\"\n"
	_, err := LoadStateFile(writeRepo(t, validFiles(sf)))
	if !errors.Is(err, ErrNoInputs) || !strings.Contains(err.Error(), "fresh") {
		t.Fatalf("err = %v, want ErrNoInputs naming fresh", err)
	}
}

func TestStateFileInvalid(t *testing.T) {
	cases := map[string]string{
		"missing file":   "",
		"version":        "version: 2\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n",
		"no states":      "version: 1\n",
		"unknown field":  "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    extra: 1\n",
		"bad name":       "version: 1\nstates:\n  Bad-Name:\n    seed: x\n    inputs: [seeds]\n",
		"empty seed":     "version: 1\nstates:\n  a:\n    seed: \"\"\n    inputs: [seeds]\n",
		"dotdot":         "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [../x]\n",
		"absolute":       "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [/etc/passwd]\n",
		"unclean":        "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds/./fresh.sh]\n",
		"missing input":  "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [nope]\n",
		"missing migr":   "version: 1\nmigrations: nope\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n",
		"missing auth":   "version: 1\nauth_config: nope.yaml\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n",
		"health no name": "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    health: [{run: x}]\n",
		"health dup":     "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    health: [{name: h, run: x}, {name: h, run: y}]\n",
		"health no run":  "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    health: [{name: h}]\n",
		"app no start":   "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    app: {ready_path: /x}\n",
		"bad token role": "version: 1\nstates:\n  a:\n    seed: x\n    inputs: [seeds]\n    tokens: {Owner: t}\n",
	}
	for name, sf := range cases {
		t.Run(name, func(t *testing.T) {
			files := validFiles(sf)
			if sf == "" {
				delete(files, StateFilePath)
			}
			if _, err := LoadStateFile(writeRepo(t, files)); err == nil {
				t.Fatal("invalid state file accepted")
			}
		})
	}
}
