package turn

import (
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/teamsource/teamsourcetest"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/teamsource"
)

func captureValidate(t *testing.T) *teamsource.WorkflowDefinition {
	t.Helper()
	specs, err := ValidateFlowSpecs()
	if err != nil {
		t.Fatal(err)
	}
	definition, err := teamsourcetest.CaptureValidate(t.Context(), specs)
	if err != nil {
		t.Fatalf("the packaged Validate graph does not capture: %v", err)
	}
	return definition
}

// The one reviewer role, its skill and the one graph ship as one set.
func TestValidateShipsOneReviewerAndOneGraph(t *testing.T) {
	definition := captureValidate(t)
	var roles, graphs []string
	for name := range definition.Files {
		switch {
		case path.Ext(name) == ".dot":
			graphs = append(graphs, name)
		case !strings.Contains(name, "/") && path.Ext(name) == ".md":
			roles = append(roles, name)
		}
	}
	sort.Strings(roles)
	if len(graphs) != 1 || strings.Join(roles, ",") != "validate-answer.md,validate-reviewer.md" {
		t.Fatalf("shipped package: graphs=%v roles=%v", graphs, roles)
	}
	if _, ok := definition.Nodes[validateReviewNode(agent.ReviewRoleReviewer)]; !ok {
		t.Fatalf("the reviewer is not captured: %v", definition.Nodes)
	}
	step, ok := validateNodeStep(definition.Profile, validateReviewNode(agent.ReviewRoleReviewer))
	if !ok || step.Name != "review" {
		t.Fatalf("the reviewer resolves to step %q %v", step.Name, ok)
	}
	for _, n := range definition.Profile.Nodes {
		if n.Action == "lf_agent" {
			t.Errorf("unexpected agent node %s: the reviewer and the answer agent are started by their steps", n.Name)
		}
	}
}

// The reviewer runs read-only, also under Codex.
func TestValidateReviewerIsReadOnly(t *testing.T) {
	policy := ValidateWorkflowPolicy()
	if policy.DefaultAccess != "" || ValidateReviewAccess != "read" {
		t.Errorf("default access %q, reviewer access %q", policy.DefaultAccess, ValidateReviewAccess)
	}
	reviewer := graphexec.Node{Name: "reviewer", Action: "lf_agent", Attrs: map[string]string{"lf_access": ValidateReviewAccess}}
	applied, err := applyNodeAccess(policy, reviewer, Request{Agent: agent.Kind(store.AgentCodex), CodexSandbox: "workspace-write"})
	if err != nil || applied.CodexSandbox != "read-only" {
		t.Errorf("reviewer under Codex: %q %v", applied.CodexSandbox, err)
	}
}
