package store

import (
	"strings"
	"testing"
)

func TestTestEnvPGServerURLAndIdentifiers(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"mysql://u:secretpw@h/db", "postgres:///db", "postgres://u:secretpw@h/%zz"} {
		_, err := parsePGURL(bad)
		if err == nil {
			t.Fatalf("%s accepted", bad)
		}
		if strings.Contains(err.Error(), "secretpw") {
			t.Fatalf("error leaks the password: %v", err)
		}
	}
	for _, scheme := range []string{"postgres", "postgresql"} {
		u, err := parsePGURL(scheme + "://admin:secretpw@db.local:5433/postgres?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		s := &PGServer{base: u}
		want := scheme + "://admin:secretpw@db.local:5433/lfc_abc?sslmode=disable"
		if got := s.DSN("lfc_abc"); got != want {
			t.Fatalf("DSN = %q, want %q", got, want)
		}
		if s.base.Path != "/postgres" {
			t.Fatalf("DSN changed the admin URL: %s", s.base.Redacted())
		}
	}
	if got := quotePGIdent(`lft_a"b`); got != `"lft_a""b"` {
		t.Fatalf("quoted identifier = %s", got)
	}
}
