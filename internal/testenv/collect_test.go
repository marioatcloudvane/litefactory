package testenv

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestStateFileAdoptionFields(t *testing.T) {
	sf := strings.Replace(validStateFile, "states:\n", "adopted: true\nlegacy: empty\nstates:\n", 1)
	f, err := LoadStateFile(writeRepo(t, validFiles(sf)))
	if err != nil {
		t.Fatalf("LoadStateFile: %v", err)
	}
	if !f.Adopted || f.Legacy != "empty" || f.LegacyState() != "empty" {
		t.Fatalf("adopted=%v legacy=%q LegacyState=%q", f.Adopted, f.Legacy, f.LegacyState())
	}

	f, err = LoadStateFile(writeRepo(t, validFiles(validStateFile)))
	if err != nil {
		t.Fatal(err)
	}
	if f.Adopted || f.Legacy != "" || f.LegacyState() != "" {
		t.Fatalf("defaults: adopted=%v legacy=%q LegacyState=%q", f.Adopted, f.Legacy, f.LegacyState())
	}

	sf = strings.Replace(validStateFile, "  empty:\n", "  initialized:\n", 1)
	if f, err = LoadStateFile(writeRepo(t, validFiles(sf))); err != nil {
		t.Fatal(err)
	}
	if got := f.LegacyState(); got != DefaultLegacyState {
		t.Fatalf("LegacyState = %q, want %q", got, DefaultLegacyState)
	}

	sf = strings.Replace(validStateFile, "states:\n", "legacy: nope\nstates:\n", 1)
	if _, err := LoadStateFile(writeRepo(t, validFiles(sf))); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown legacy state: err = %v, want an error naming it", err)
	}
	sf = strings.Replace(validStateFile, "states:\n", "adopted: maybe\nstates:\n", 1)
	if _, err := LoadStateFile(writeRepo(t, validFiles(sf))); err == nil {
		t.Fatal("non-boolean adopted accepted")
	}
}

func TestAdopted(t *testing.T) {
	missing := validFiles(validStateFile)
	delete(missing, StateFilePath)
	if got, err := Adopted(writeRepo(t, missing)); got || err != nil {
		t.Fatalf("missing file: Adopted = %v, %v; want false, nil", got, err)
	}
	if got, err := Adopted(writeRepo(t, validFiles(validStateFile))); got || err != nil {
		t.Fatalf("not adopted: Adopted = %v, %v; want false, nil", got, err)
	}
	sf := strings.Replace(validStateFile, "states:\n", "adopted: true\nstates:\n", 1)
	if got, err := Adopted(writeRepo(t, validFiles(sf))); !got || err != nil {
		t.Fatalf("adopted: Adopted = %v, %v; want true, nil", got, err)
	}
	if _, err := Adopted(writeRepo(t, validFiles("version: 2\n"))); err == nil {
		t.Fatal("invalid state file: Adopted returned no error")
	}
}

func TestCollect(t *testing.T) {
	file := func(adopted bool, legacy string) *StateFile {
		return &StateFile{Version: 1, Adopted: adopted, Legacy: legacy, States: map[string]State{
			"fresh": {Name: "fresh"}, "initialized": {Name: "initialized"},
		}}
	}
	tests := []CollectedTest{{ID: "t::a", State: "fresh"}, {ID: "t::b"}, {ID: "t::c", State: "initialized"}, {ID: "t::d"}}

	t.Run("no state file", func(t *testing.T) {
		res, err := Collect(nil, []CollectedTest{{ID: "t::b"}})
		if err != nil {
			t.Fatal(err)
		}
		if want := []Resolved{{ID: "t::b", Legacy: true}}; !slices.Equal(res.Tests, want) {
			t.Fatalf("tests = %+v, want %+v", res.Tests, want)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "t::b") {
			t.Fatalf("warnings = %q", res.Warnings)
		}
		if _, err := Collect(nil, []CollectedTest{{ID: "t::a", State: "fresh"}}); err == nil {
			t.Fatal("declared state without a state file accepted")
		}
	})

	t.Run("before adoption", func(t *testing.T) {
		res, err := Collect(file(false, ""), tests)
		if err != nil {
			t.Fatal(err)
		}
		want := []Resolved{
			{ID: "t::a", State: "fresh"}, {ID: "t::b", State: "initialized", Legacy: true},
			{ID: "t::c", State: "initialized"}, {ID: "t::d", State: "initialized", Legacy: true},
		}
		if !slices.Equal(res.Tests, want) {
			t.Fatalf("tests = %+v, want %+v", res.Tests, want)
		}
		if len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0], "t::b") || !strings.Contains(res.Warnings[1], "t::d") {
			t.Fatalf("warnings = %q, want one naming each undeclared test", res.Warnings)
		}
	})

	t.Run("explicit legacy", func(t *testing.T) {
		res, err := Collect(file(false, "fresh"), []CollectedTest{{ID: "t::b"}})
		if err != nil {
			t.Fatal(err)
		}
		if res.Tests[0].State != "fresh" || !res.Tests[0].Legacy {
			t.Fatalf("tests = %+v", res.Tests)
		}
	})

	t.Run("after adoption", func(t *testing.T) {
		_, err := Collect(file(true, ""), tests)
		var cerr *CollectError
		if !errors.As(err, &cerr) {
			t.Fatalf("err = %v, want *CollectError", err)
		}
		if !slices.Equal(cerr.Undeclared, []string{"t::b", "t::d"}) {
			t.Fatalf("undeclared = %v", cerr.Undeclared)
		}
		for _, id := range []string{"t::b", "t::d"} {
			want := "test " + id + ` declares no named state; add @pytest.mark.state("initialized")`
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not contain %q", err, want)
			}
		}
		res, err := Collect(file(true, ""), []CollectedTest{{ID: "t::a", State: "fresh"}})
		if err != nil || len(res.Warnings) != 0 || len(res.Tests) != 1 {
			t.Fatalf("all declared: %+v, %v", res, err)
		}
	})

	t.Run("unknown state", func(t *testing.T) {
		_, err := Collect(file(false, ""), []CollectedTest{{ID: "t::x", State: "nope"}})
		if err == nil || !strings.Contains(err.Error(), "t::x") || !strings.Contains(err.Error(), "nope") {
			t.Fatalf("err = %v, want an error naming t::x and nope", err)
		}
	})
}

// TestTP011_CollectionAdoptionAndPerProcessCopies covers AC-001: before
// adoption undeclared tests run in the legacy state with a warning and
// nothing fails; after adoption an undeclared test fails collection with a
// message naming it; a declared test's process gets TEST_DATABASE_URL of its
// own copy of its state.
func TestTP011_CollectionAdoptionAndPerProcessCopies(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		tests := []CollectedTest{
			{ID: "tests/test_notes.py::test_create", State: "fresh"},
			{ID: "tests/test_legacy.py::test_old"},
		}

		f, err := LoadStateFile(e.repoDir)
		if err != nil {
			t.Fatal(err)
		}
		if adopted, err := Adopted(e.repoDir); adopted || err != nil {
			t.Fatalf("fixture Adopted = %v, %v; want false, nil", adopted, err)
		}
		res, err := Collect(f, tests)
		if err != nil {
			t.Fatalf("Collect before adoption: %v", err)
		}
		legacy := res.Tests[1]
		if !legacy.Legacy || legacy.State != "initialized" || legacy.ID != tests[1].ID {
			t.Fatalf("undeclared test resolved to %+v, want legacy state initialized", legacy)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], tests[1].ID) {
			t.Fatalf("warnings = %q, want one naming %s", res.Warnings, tests[1].ID)
		}

		s := e.service(nil)
		process := map[string]*Descriptor{}
		for _, worker := range []string{"gw0", "gw1"} {
			process[worker] = e.request(t, s, res.Tests[0].State, RequestOptions{})
		}
		seen := map[string]string{}
		for worker, d := range process {
			if d.State != "fresh" {
				t.Fatalf("%s got state %q, want fresh", worker, d.State)
			}
			env := d.Env()
			if !slices.Contains(env, "TEST_DATABASE_URL="+d.DSN) || !slices.Contains(env, "LF_TESTENV_STATE=fresh") {
				t.Fatalf("%s env = %q, want its own TEST_DATABASE_URL and LF_TESTENV_STATE", worker, env)
			}
			if prev, dup := seen[d.DSN]; dup {
				t.Fatalf("workers %s and %s share copy %s", prev, worker, d.DSN)
			}
			seen[d.DSN] = worker
		}
		e.writeRow(t, process["gw0"].DSN, "written-by-gw0")
		if rows := e.rows(t, process["gw1"].DSN); len(rows) != 0 {
			t.Fatalf("gw1 sees rows %v written by gw0", rows)
		}

		editFile(t, e.repoDir, StateFilePath, "version: 1\n", "version: 1\nadopted: true\n")
		if adopted, err := Adopted(e.repoDir); !adopted || err != nil {
			t.Fatalf("Adopted after adoption = %v, %v; want true, nil", adopted, err)
		}
		if f, err = LoadStateFile(e.repoDir); err != nil {
			t.Fatal(err)
		}
		_, err = Collect(f, tests)
		if err == nil || !strings.Contains(err.Error(), "test "+tests[1].ID+" declares no named state") {
			t.Fatalf("Collect after adoption: err = %v, want a collection error naming %s", err, tests[1].ID)
		}
		if strings.Contains(err.Error(), tests[0].ID) {
			t.Fatalf("error %q names the declared test", err)
		}
	})
}
