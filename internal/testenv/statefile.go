package testenv

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// StateFilePath is the state file's path relative to the repository checkout.
const StateFilePath = ".litefactory/test-states.yaml"

// ErrNoInputs reports a state that declares no inputs. Without inputs the
// template hash cannot see a change to the seed, so the factory refuses it.
var ErrNoInputs = errors.New("state declares no inputs")

var (
	stateNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	tokenRoleRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// StateFile is the decoded state file of a repository.
type StateFile struct {
	Version int
	// Migrations is an optional file or directory hashed for every state.
	Migrations string
	// AuthConfig is an optional file hashed for every state.
	AuthConfig string `yaml:"auth_config"`
	// Adopted says every test declares its named state. Before adoption an
	// undeclared test runs in the legacy state; after it, collection fails.
	Adopted bool `yaml:"adopted"`
	// Legacy is the state undeclared tests run in before adoption. Empty
	// means "initialized" when that state is declared.
	Legacy string `yaml:"legacy"`
	States map[string]State
}

// State is one named database state.
type State struct {
	// Name is the state's key in the state file.
	Name string `yaml:"-"`
	// Seed is a shell command that fills the database at TEST_DATABASE_URL.
	Seed string
	// Inputs are the files and directories the state depends on.
	Inputs []string
	Health []HealthCheck
	App    *AppSpec
	// Tokens are test-only credentials by role.
	Tokens map[string]string
}

// HealthCheck is a shell command that must succeed against a copy before
// the copy is handed out.
type HealthCheck struct {
	Name string
	Run  string
}

// AppSpec is the optional application started against a copy.
type AppSpec struct {
	// Start is a long-running shell command serving on 127.0.0.1:$PORT.
	Start string
	// ReadyPath is polled until the app answers; empty means "/".
	ReadyPath string `yaml:"ready_path"`
}

// LoadStateFile reads and validates the state file of the checkout at repoDir.
func LoadStateFile(repoDir string) (*StateFile, error) {
	file := filepath.Join(repoDir, filepath.FromSlash(StateFilePath))
	//nolint:gosec // G304: the fixed state file path inside the repository checkout.
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read state file: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f StateFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("decode %s: %w", StateFilePath, err)
	}
	if err := f.validate(repoDir); err != nil {
		return nil, fmt.Errorf("%s: %w", StateFilePath, err)
	}
	return &f, nil
}

// State returns the state called name.
func (f *StateFile) State(name string) (State, error) {
	st, ok := f.States[name]
	if !ok {
		return State{}, fmt.Errorf("unknown state %q", name)
	}
	return st, nil
}

func (f *StateFile) validate(repoDir string) error {
	if f.Version != 1 {
		return fmt.Errorf("unsupported version %d, want 1", f.Version)
	}
	if len(f.States) == 0 {
		return errors.New("no states declared")
	}
	if f.Migrations != "" {
		if err := checkPath(repoDir, f.Migrations); err != nil {
			return fmt.Errorf("migrations: %w", err)
		}
	}
	if f.AuthConfig != "" {
		if err := checkPath(repoDir, f.AuthConfig); err != nil {
			return fmt.Errorf("auth_config: %w", err)
		}
	}
	if f.Legacy != "" {
		if _, ok := f.States[f.Legacy]; !ok {
			return fmt.Errorf("legacy: unknown state %q", f.Legacy)
		}
	}
	names := make([]string, 0, len(f.States))
	for name := range f.States {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		st := f.States[name]
		st.Name = name
		if err := st.validate(repoDir); err != nil {
			return fmt.Errorf("state %q: %w", name, err)
		}
		f.States[name] = st
	}
	return nil
}

func (st State) validate(repoDir string) error {
	if !stateNameRE.MatchString(st.Name) {
		return fmt.Errorf("name must match %s", stateNameRE)
	}
	if strings.TrimSpace(st.Seed) == "" {
		return errors.New("seed is empty")
	}
	if len(st.Inputs) == 0 {
		return ErrNoInputs
	}
	for _, in := range st.Inputs {
		if err := checkPath(repoDir, in); err != nil {
			return fmt.Errorf("input: %w", err)
		}
	}
	seen := map[string]bool{}
	for _, h := range st.Health {
		if strings.TrimSpace(h.Name) == "" {
			return errors.New("health check without name")
		}
		if seen[h.Name] {
			return fmt.Errorf("duplicate health check %q", h.Name)
		}
		seen[h.Name] = true
		if strings.TrimSpace(h.Run) == "" {
			return fmt.Errorf("health check %q: run is empty", h.Name)
		}
	}
	if st.App != nil && strings.TrimSpace(st.App.Start) == "" {
		return errors.New("app: start is empty")
	}
	for role := range st.Tokens {
		if !tokenRoleRE.MatchString(role) {
			return fmt.Errorf("token role %q must match %s", role, tokenRoleRE)
		}
	}
	return nil
}

// checkPath requires p to be a clean, slash-separated path relative to
// repoDir that stays inside it and exists.
func checkPath(repoDir, p string) error {
	if p == "" || path.IsAbs(p) || filepath.IsAbs(p) || path.Clean(p) != p || p == "." {
		return fmt.Errorf("%q is not a clean relative path", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return fmt.Errorf("%q leaves the repository", p)
		}
	}
	if _, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(p))); err != nil {
		return fmt.Errorf("%q: %w", p, err)
	}
	return nil
}
