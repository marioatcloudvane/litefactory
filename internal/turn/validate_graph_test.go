package turn

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/teamsource/teamsourcetest"
)

func TestAgentBudgetAttributeIsValidatedAndBounded(t *testing.T) {
	for value, ok := range map[string]bool{"1": true, "15": true, "60": true, "0": false, "1440": true, "1441": false, "-3": false, "15m": false, "": false} {
		_, present, err := graphexec.AgentBudget(map[string]string{graphexec.BudgetAttribute: value})
		if ok && (err != nil || !present) || !ok && err == nil {
			t.Errorf("budget %q: present=%v err=%v", value, present, err)
		}
	}
	if m, present, err := graphexec.AgentBudget(nil); err != nil || present || m != 0 {
		t.Errorf("no budget: %v %v %v", m, present, err)
	}
	if m, _, _ := graphexec.AgentBudget(map[string]string{graphexec.BudgetAttribute: "15"}); m != 15 {
		t.Errorf("15 minutes is %v", m)
	}
	// The generic agent action admits the attribute for every workflow.
	if _, ok := graphexec.AgentAttributes()[graphexec.BudgetAttribute]; !ok {
		t.Error("the agent action does not declare lf_budget")
	}
}

// Every installable team's Validate graph validates against the registry.
func TestValidateTeamGraphsValidate(t *testing.T) {
	specs, err := ValidateFlowSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for _, team := range sourceTeams(t) {
		source, err := teamsourcetest.Workflow(t.Context(), team, "validate")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := fs.ReadFile(source, "validate.dot")
		if err != nil {
			t.Fatal(err)
		}
		profile, err := graphexec.ParseProfile(raw)
		if err != nil {
			t.Fatalf("%s: %v", team, err)
		}
		if err := graphexec.Validate(profile, specs); err != nil {
			t.Errorf("team %s no longer validates: %v", team, err)
		}
	}
}

// sourceTeams lists every installable team folder under teams/source, so
// team-graph tests follow what `litefactory team install` can install.
func sourceTeams(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(teamsourcetest.RepoRoot(), "teams", "source"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(teamsourcetest.RepoRoot(), "teams", "source", entry.Name(), "release.json")); err == nil {
			out = append(out, entry.Name())
		}
	}
	if len(out) == 0 {
		t.Fatal("teams/source holds no team")
	}
	slices.Sort(out)
	return out
}
