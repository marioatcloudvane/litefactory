package testscope

import (
	"slices"
	"testing"
)

func TestPathClasses(t *testing.T) {
	cases := []struct {
		path                               string
		test, state, pipeline, deny, allow bool
	}{
		{"internal/turn/x_test.go", true, false, false, true, true},
		{"tests/test_orders.py", true, false, false, true, true},
		{"app/test_orders.py", true, false, false, true, true},
		{"web/src/a.spec.ts", true, false, false, true, true},
		{"src/FooTests.cs", true, false, false, true, true},
		{"tests/conftest.py", true, true, false, true, true},
		{"conftest.py", false, true, false, true, true},
		{".litefactory/test-states.yaml", false, true, false, true, true},
		{"db/seeds/users.sql", false, true, false, true, true},
		{"seeds/users.sql", false, true, false, true, true},
		{"docker-compose.yml", false, true, false, true, true},
		{"docker-compose.test.yaml", true, true, false, true, true},
		{"compose.yaml", false, true, false, true, true},
		{".github/workflows/ci.yml", false, false, true, false, true},
		{".gitlab-ci.yml", false, false, true, false, true},
		{".aiteam/notes/plan.md", false, false, false, false, true},
		{"Makefile", false, false, false, false, false},
		{"app/orders.py", false, false, false, false, false},
		{"internal/turn/x.go", false, false, false, false, false},
		{"composer.json", false, false, false, false, false},
	}
	for _, c := range cases {
		if got := IsTestPath(c.path); got != c.test {
			t.Errorf("IsTestPath(%q) = %v", c.path, got)
		}
		if got := IsStatePath(c.path); got != c.state {
			t.Errorf("IsStatePath(%q) = %v", c.path, got)
		}
		if got := IsPipelinePath(c.path); got != c.pipeline {
			t.Errorf("IsPipelinePath(%q) = %v", c.path, got)
		}
		if got := WorkerDenied(c.path); got != c.deny {
			t.Errorf("WorkerDenied(%q) = %v", c.path, got)
		}
		if got := EngineerAllowed(c.path); got != c.allow {
			t.Errorf("EngineerAllowed(%q) = %v", c.path, got)
		}
	}
}

func TestTPTokenAndSelector(t *testing.T) {
	if got := TPToken("TP-010"); got != "tp_010" {
		t.Fatalf("TPToken = %q", got)
	}
	for _, bad := range []string{"", "TP-", "TP-1a", "AC-001"} {
		if got := TPToken(bad); got != "" {
			t.Fatalf("TPToken(%q) = %q", bad, got)
		}
	}
	if got := TPSelector([]string{"TP-010", "bad", "TP-011", "TP-010"}); got != "tp_010 or tp_011" {
		t.Fatalf("TPSelector = %q", got)
	}
	if got := TPSelector(nil); got != "" {
		t.Fatalf("TPSelector(nil) = %q", got)
	}
}

func TestStoryTPIDs(t *testing.T) {
	body := "Goal\nTP-010 unit: orders\n- TP-011 integration\n| TP-012 | e2e |\nSee TP-099 inline\nTP-010 again\n"
	if got := StoryTPIDs(body); !slices.Equal(got, []string{"TP-010", "TP-011", "TP-012"}) {
		t.Fatalf("StoryTPIDs = %v", got)
	}
}
