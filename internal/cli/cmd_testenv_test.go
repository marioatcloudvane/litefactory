package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/testenv"
)

func runTestEnvCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, diag bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &diag, Stdin: strings.NewReader(stdin), Logger: slog.New(slog.DiscardHandler)}
	code := NewRouter("litefactory", env, Commands()).Run(context.Background(), append([]string{"testenv"}, args...))
	return code, out.String(), diag.String()
}

func testEnvRepo(t *testing.T, header string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".litefactory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "seeds"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "version: 1\n" + header + "states:\n  initialized:\n    seed: \"true\"\n    inputs: [seeds]\n"
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(testenv.StateFilePath)), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTestEnvCollectCommand(t *testing.T) {
	input := `{"tests":[{"id":"t.py::a","state":"initialized"},{"id":"t.py::b"}]}`

	code, out, diag := runTestEnvCLI(t, input, "collect", "--repo-dir", testEnvRepo(t, ""))
	if code != ExitOK {
		t.Fatalf("before adoption: exit %d, stderr %s", code, diag)
	}
	var res testenv.CollectResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if len(res.Tests) != 2 || !res.Tests[1].Legacy || res.Tests[1].State != "initialized" || len(res.Warnings) != 1 {
		t.Fatalf("result = %+v", res)
	}

	code, out, _ = runTestEnvCLI(t, `{"tests":[{"id":"t.py::b"}]}`, "collect", "--repo-dir", t.TempDir())
	if code != ExitOK || !strings.Contains(out, `"legacy": true`) {
		t.Fatalf("no state file: exit %d, out %s", code, out)
	}

	code, _, diag = runTestEnvCLI(t, input, "collect", "--repo-dir", testEnvRepo(t, "adopted: true\n"))
	if code != ExitFailure || !strings.Contains(diag, "test t.py::b declares no named state") {
		t.Fatalf("after adoption: exit %d, stderr %q; want failure naming t.py::b", code, diag)
	}

	if code, _, _ = runTestEnvCLI(t, "not json", "collect", "--repo-dir", t.TempDir()); code != ExitFailure {
		t.Fatalf("bad input: exit %d", code)
	}
}

func TestTestEnvRequestReleaseUsage(t *testing.T) {
	if code, _, _ := runTestEnvCLI(t, "", "request"); code != ExitUsage {
		t.Fatalf("request without --state: exit %d, want %d", code, ExitUsage)
	}
	if code, _, _ := runTestEnvCLI(t, "", "release"); code != ExitUsage {
		t.Fatalf("release without --id: exit %d, want %d", code, ExitUsage)
	}
}
