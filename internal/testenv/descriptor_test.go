package testenv

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestDescriptorEnv(t *testing.T) {
	d := &Descriptor{
		ID: "lfc_1", State: "base", Hash: "h1", Template: "lft_1",
		DSN: "postgres://x/lfc_1", AppURL: "http://127.0.0.1:9",
		Tokens: map[string]string{"owner": "secret-owner", "read-only": "secret-ro"},
	}
	want := []string{
		"LF_TESTENV_HASH=h1",
		"LF_TESTENV_ID=lfc_1",
		"LF_TESTENV_STATE=base",
		"LF_TESTENV_TOKEN_OWNER=secret-owner",
		"LF_TESTENV_TOKEN_READ_ONLY=secret-ro",
		"TEST_BASE_URL=http://127.0.0.1:9",
		"TEST_DATABASE_URL=postgres://x/lfc_1",
	}
	if got := d.Env(); !slices.Equal(got, want) {
		t.Fatalf("Env() = %q, want %q", got, want)
	}

	d.AppURL = ""
	for _, kv := range d.Env() {
		if strings.HasPrefix(kv, "TEST_BASE_URL=") {
			t.Fatalf("Env() without app has %q", kv)
		}
	}
}

func TestDescriptorJSONAndReportHideTokens(t *testing.T) {
	d := &Descriptor{
		ID: "lfc_1", State: "base", Hash: "h1", Template: "lft_1", DSN: "postgres://x/lfc_1",
		Tokens: map[string]string{"owner": "secret-owner"},
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "secret-owner") {
		t.Fatalf("JSON leaks token: %s", b)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["app_url"]; ok {
		t.Fatalf("JSON has app_url without an app: %s", b)
	}
	for _, k := range []string{"id", "state", "hash", "template", "dsn"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("JSON misses %q: %s", k, b)
		}
	}
	tokens, _ := got["tokens"].(map[string]any)
	if tokens["owner"] != "LF_TESTENV_TOKEN_OWNER" {
		t.Fatalf("tokens = %v, want owner -> LF_TESTENV_TOKEN_OWNER", got["tokens"])
	}

	if r := d.Report(); strings.Contains(r, "secret-owner") || !strings.Contains(r, "lfc_1") {
		t.Fatalf("Report() = %q", r)
	}
}

func TestRedact(t *testing.T) {
	tokens := map[string]string{"a": "abc", "b": "abcdef", "empty": ""}
	got := redact("x abcdef y abc z", tokens)
	if want := "x [redacted] y [redacted] z"; got != want {
		t.Fatalf("redact = %q, want %q", got, want)
	}
	if got := redact("plain", nil); got != "plain" {
		t.Fatalf("redact with no tokens = %q", got)
	}
}

func TestRedactRepairReport(t *testing.T) {
	e := &RepairError{State: "base", Template: "lft_1", Check: "login",
		Output: redact("token secret-owner rejected", map[string]string{"owner": "secret-owner"})}
	r := e.Report()
	if strings.Contains(r, "secret-owner") || !strings.Contains(r, `"base"`) || !strings.Contains(r, `"login"`) {
		t.Fatalf("Report() = %q", r)
	}
}
