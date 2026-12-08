package testenv

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestTP005_TemplatesBuiltOnceAndRebuiltOnChange covers AC-001 end to end on
// an empty server with the repo-states fixture.
func TestTP005_TemplatesBuiltOnceAndRebuiltOnChange(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		if got := e.databases(t, TemplatePrefix); len(got) != 0 {
			t.Fatalf("server not empty before the test: %v", got)
		}
		s := e.service(nil)

		first := map[string]BuildResult{}
		for _, state := range []string{"fresh", "initialized"} {
			res, err := s.Build(ctx, state)
			if err != nil {
				t.Fatalf("Build(%s): %v", state, err)
			}
			if !res.Built {
				t.Errorf("first Build(%s): Built = false, want true", state)
			}
			if want := TemplateName(state, res.Hash); res.Template != want {
				t.Errorf("Build(%s): Template = %q, want TemplateName(state, hash) = %q", state, res.Template, want)
			}
			if !strings.HasPrefix(res.Template, TemplatePrefix+state+"_") {
				t.Errorf("Build(%s): Template = %q, want prefix %q", state, res.Template, TemplatePrefix+state+"_")
			}
			if !e.hasDatabase(t, res.Template) {
				t.Errorf("Build(%s): template %s is not on the server", state, res.Template)
			}
			if e.fake != nil && !e.fake.isTemplate(res.Template) {
				t.Errorf("Build(%s): %s is not marked as a template", state, res.Template)
			}
			first[state] = res
		}
		if first["fresh"].Template == first["initialized"].Template {
			t.Fatalf("fresh and initialized share template %s", first["fresh"].Template)
		}

		// Reused while nothing changes: by this service, and by a new
		// service over the same server and registry.
		for i, svc := range []*Service{s, e.service(nil)} {
			for _, state := range []string{"fresh", "initialized"} {
				res, err := svc.Build(ctx, state)
				if err != nil {
					t.Fatalf("rebuild %d of %s: %v", i, state, err)
				}
				if res.Built || res.Template != first[state].Template || res.Hash != first[state].Hash {
					t.Errorf("unchanged Build(%s) #%d = %+v; want reuse of %s with Built=false", state, i, res, first[state].Template)
				}
			}
		}
		for _, state := range []string{"fresh", "initialized"} {
			if n := seedRuns(t, e.repoDir, state); n != 1 {
				t.Errorf("seed of %s ran %d times, want 1", state, n)
			}
			if n := e.server.builds(first[state].Template); n != 1 {
				t.Errorf("template %s created %d times, want 1", first[state].Template, n)
			}
		}
		if got := e.databases(t, TemplatePrefix); len(got) != 2 {
			t.Errorf("templates on the server = %v, want exactly the two built", got)
		}

		// Each change builds a new template name for every state it touches.
		seen := map[string]string{first["fresh"].Template: "original"}
		changes := []struct {
			name   string
			change func()
		}{
			{"migration", func() {
				appendFile(t, e.repoDir, "db/migrations/001_init.sql", "CREATE INDEX notes_body ON notes (body);\n")
			}},
			{"seed", func() {
				editFile(t, e.repoDir, ".litefactory/test-states.yaml",
					`seed: 'LF_TESTENV_HELPER=seed "$LF_TESTENV_FIXTURE_BIN" fresh'`,
					`seed: 'LF_TESTENV_SEED_REVISION=2 LF_TESTENV_HELPER=seed "$LF_TESTENV_FIXTURE_BIN" fresh'`)
			}},
			{"auth config", func() {
				appendFile(t, e.repoDir, "config/auth.yaml", "  - viewer\n")
			}},
			{"declared input", func() {
				appendFile(t, e.repoDir, "seeds/fresh.sql", "-- second revision\n")
			}},
		}
		for _, c := range changes {
			before := seedRuns(t, e.repoDir, "fresh")
			c.change()
			res, err := s.Build(ctx, "fresh")
			if err != nil {
				t.Fatalf("Build(fresh) after changing the %s: %v", c.name, err)
			}
			if !res.Built {
				t.Errorf("Build(fresh) after changing the %s: Built = false, want true", c.name)
			}
			if prev, dup := seen[res.Template]; dup {
				t.Errorf("Build(fresh) after changing the %s returned %s, already used after %s", c.name, res.Template, prev)
			}
			seen[res.Template] = c.name
			if want := TemplateName("fresh", res.Hash); res.Template != want {
				t.Errorf("after changing the %s: Template = %q, want %q", c.name, res.Template, want)
			}
			if got := seedRuns(t, e.repoDir, "fresh"); got != before+1 {
				t.Errorf("after changing the %s: seed ran %d more times, want 1", c.name, got-before)
			}
			again, err := s.Build(ctx, "fresh")
			if err != nil {
				t.Fatalf("second Build(fresh) after changing the %s: %v", c.name, err)
			}
			if again.Built || again.Template != res.Template {
				t.Errorf("second Build(fresh) after changing the %s = %+v; want reuse of %s", c.name, again, res.Template)
			}
		}

		// The shared migration and auth config also changed initialized.
		res, err := s.Build(ctx, "initialized")
		if err != nil {
			t.Fatalf("Build(initialized) after the changes: %v", err)
		}
		if !res.Built || res.Template == first["initialized"].Template {
			t.Errorf("Build(initialized) after migration and auth changes = %+v; want a new template", res)
		}
	})
}

// TestTP005_StateWithoutInputsIsRefused covers the refusal of a state that
// declares no inputs.
func TestTP005_StateWithoutInputsIsRefused(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		appendFile(t, e.repoDir, ".litefactory/test-states.yaml",
			"  bare:\n    seed: 'LF_TESTENV_HELPER=seed \"$LF_TESTENV_FIXTURE_BIN\" fresh'\n")
		s := e.service(nil)

		if _, err := s.Build(ctx, "bare"); !errors.Is(err, ErrNoInputs) {
			t.Errorf("Build(bare) error = %v, want ErrNoInputs", err)
		}
		if _, err := s.Request(ctx, "bare", RequestOptions{}); !errors.Is(err, ErrNoInputs) {
			t.Errorf("Request(bare) error = %v, want ErrNoInputs", err)
		}
		if got := e.databases(t, TemplatePrefix); len(got) != 0 {
			t.Errorf("templates created for a refused state: %v", got)
		}
		if got := e.databases(t, CopyPrefix); len(got) != 0 {
			t.Errorf("copies created for a refused state: %v", got)
		}
		if n := seedRuns(t, e.repoDir, "fresh"); n != 0 {
			t.Errorf("seed ran %d times for a refused state, want 0", n)
		}
	})
}
