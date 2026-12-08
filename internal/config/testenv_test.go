package config

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestTestEnvSettings_DefaultAndTemplate(t *testing.T) {
	t.Parallel()
	if d := Defaults(); d.TestEnv != DefaultTestEnv() || d.TestEnv.PostgresURLEnv != "LF_TESTENV_POSTGRES_URL" ||
		d.TestEnv.PoolSize != 2 || d.TestEnv.DiskBoundMB != 10240 || d.TestEnv.LeaseTTLMinutes != 360 {
		t.Fatalf("test_env defaults = %+v", d.TestEnv)
	}
	contents := string(DefaultFileContents())
	lines := []string{
		"  postgres_url_env: \"LF_TESTENV_POSTGRES_URL\"\n",
		"  pool_size: 2 # warm copies per template; valid range: 0..32\n",
		"  disk_bound_mb: 10240 # total size of test databases in MiB, 0 means no bound; valid range: 0..10000000\n",
		"  lease_ttl_minutes: 360 # a lease held longer is treated as leaked; valid range: 1..10080\n",
	}
	for _, line := range lines {
		if !strings.Contains(contents, line) {
			t.Fatalf("config template does not document %q:\n%s", line, contents)
		}
	}
	cfg, err := Decode(strings.NewReader(contents))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate default file: %v", err)
	}
	if cfg.TestEnv.DiskBoundBytes() != 10240<<20 || cfg.TestEnv.LeaseTTL() != 6*time.Hour {
		t.Fatalf("decoded test_env = %+v", cfg.TestEnv)
	}
	stripped := contents
	for _, line := range lines {
		stripped = strings.Replace(stripped, line, "", 1)
	}
	stripped = strings.Replace(stripped, "test_env:\n", "", 1)
	cfg, err = Decode(strings.NewReader(stripped))
	if err != nil {
		t.Fatalf("Decode without section: %v", err)
	}
	if cfg.TestEnv != DefaultTestEnv() {
		t.Fatalf("omitted test_env = %+v, want defaults", cfg.TestEnv)
	}
	explicit := strings.Replace(contents, lines[0], "  postgres_url_env: \"MY_PG_URL\"\n", 1)
	explicit = strings.Replace(explicit, lines[2], "  disk_bound_mb: 0\n", 1)
	cfg, err = Decode(strings.NewReader(explicit))
	if err != nil {
		t.Fatalf("Decode explicit keys: %v", err)
	}
	if cfg.TestEnv.PostgresURLEnv != "MY_PG_URL" || cfg.TestEnv.DiskBoundMB != 0 || cfg.TestEnv.DiskBoundBytes() != 0 {
		t.Fatalf("explicit test_env = %+v", cfg.TestEnv)
	}
}

func TestTestEnvSettings_Validate(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		edit    func(*TestEnv)
		wantErr string
	}{
		{"defaults", func(*TestEnv) {}, ""},
		{"no pool", func(e *TestEnv) { e.PoolSize = 0 }, ""},
		{"max pool", func(e *TestEnv) { e.PoolSize = 32 }, ""},
		{"pool too big", func(e *TestEnv) { e.PoolSize = 33 }, "test_env.pool_size"},
		{"negative pool", func(e *TestEnv) { e.PoolSize = -1 }, "test_env.pool_size"},
		{"unbounded disk", func(e *TestEnv) { e.DiskBoundMB = 0 }, ""},
		{"disk too big", func(e *TestEnv) { e.DiskBoundMB = 10000001 }, "test_env.disk_bound_mb"},
		{"negative disk", func(e *TestEnv) { e.DiskBoundMB = -1 }, "test_env.disk_bound_mb"},
		{"zero ttl", func(e *TestEnv) { e.LeaseTTLMinutes = 0 }, "test_env.lease_ttl_minutes"},
		{"max ttl", func(e *TestEnv) { e.LeaseTTLMinutes = 10080 }, ""},
		{"ttl too long", func(e *TestEnv) { e.LeaseTTLMinutes = 10081 }, "test_env.lease_ttl_minutes"},
		{"underscore env", func(e *TestEnv) { e.PostgresURLEnv = "_PG_1" }, ""},
		{"empty env", func(e *TestEnv) { e.PostgresURLEnv = "" }, "test_env.postgres_url_env"},
		{"lowercase env", func(e *TestEnv) { e.PostgresURLEnv = "pg_url" }, "test_env.postgres_url_env"},
		{"digit first", func(e *TestEnv) { e.PostgresURLEnv = "1PG" }, "test_env.postgres_url_env"},
		{"url as name", func(e *TestEnv) { e.PostgresURLEnv = "postgres://u@h/db" }, "test_env.postgres_url_env"},
	} {
		cfg, err := Decode(bytes.NewReader(DefaultFileContents()))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		tt.edit(&cfg.TestEnv)
		err = cfg.Validate()
		if tt.wantErr == "" && err != nil {
			t.Errorf("%s: unexpected error %v", tt.name, err)
		}
		if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s: err = %v, want %s", tt.name, err, tt.wantErr)
		}
	}
}
