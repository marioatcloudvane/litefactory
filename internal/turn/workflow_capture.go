package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/teamsource"
)

// WorkflowSourceResolver returns owned linked-package bytes or a refusal.
// It must never execute a graph or grant package-owned authority.
type WorkflowSourceResolver func(context.Context, store.Repo, agent.Workflow, graphexec.Registry) (*teamsource.WorkflowDefinition, error)

func capturedWorkflow(ctx context.Context, o Options, req Request, workflow agent.Workflow, specs graphexec.Registry) (*teamsource.WorkflowDefinition, error) {
	session, err := o.DB.GetSession(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	repo, err := executionRepository(ctx, o.DB, session)
	if err != nil {
		return nil, err
	}
	fail := func(cause error) (*teamsource.WorkflowDefinition, error) {
		return nil, fmt.Errorf("repository %s requested workflow %s: %w", repo.Path, workflow, cause)
	}
	saved, err := o.DB.WorkflowCaptureForAdmission(ctx, req.SessionID, req.Trigger.CommentID, string(workflow))
	if err == nil {
		definition, restoreErr := restoreWorkflow(ctx, o.DB, saved, workflow, specs)
		if moved := repinAtNodeBoundary(ctx, o, req, session, repo, workflow, specs, saved, restoreErr); moved != nil {
			definition, restoreErr = moved, nil
		}
		if restoreErr == nil {
			if err := admitDenySelections(o, definition.Profile); err != nil {
				return fail(err)
			}
			return definition, nil
		}
		if !supersedesObsoleteCapture(req, saved, workflow, restoreErr) {
			return fail(restoreErr)
		}
		// The owner replied on an instance whose retained graph a rework made
		// obsolete. Admission starts a successor on the installed graph and
		// hands it the old instance's saved result and this reply.
		if o.Logger != nil {
			o.Logger.WarnContext(ctx, "retained workflow graph is obsolete; starting a successor", "workflow", workflow, "capture", saved.ID, "instance", saved.InstanceID, "error", restoreErr)
		}
	} else if !errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrGraphInvariant) {
		return fail(fmt.Errorf("refuse retained workflow: %w", err))
	}
	definition, err := installedWorkflow(ctx, o, session, repo, workflow, specs)
	if err != nil {
		return fail(err)
	}
	return definition, nil
}

// installedWorkflow reads and verifies the workflow package installed now.
func installedWorkflow(ctx context.Context, o Options, session store.Session, repo store.Repo, workflow agent.Workflow, specs graphexec.Registry) (*teamsource.WorkflowDefinition, error) {
	if o.WorkflowSource == nil {
		return nil, errors.New("installed workflow source resolver is required")
	}
	definition, err := o.WorkflowSource(ctx, repo, workflow, specs)
	if err != nil {
		return nil, err
	}
	if definition == nil || definition.Profile == nil {
		return nil, errors.New("linked installed workflow definition is missing")
	}
	if definition.Origin.Kind != "local" && definition.Origin.Kind != "fetched" {
		return nil, errors.New("fresh workflow requires local or fetched installed provenance")
	}
	if definition.StackProfile != nil {
		if err := admitStackProfile(ctx, o, session, repo, definition); err != nil {
			return nil, err
		}
	}
	if err := store.ValidateWorkflowProvenance(store.WorkflowProvenance(definition.Origin)); err != nil {
		return nil, err
	}
	verified, err := teamsource.CaptureWorkflowIdentity(ctx, teamsource.RetainedFiles(definition.Files), definition.Origin.GraphFile, definition.Origin.Team, workflow, specs)
	if err != nil {
		return nil, err
	}
	if verified.Digest != definition.Digest || verified.Profile.Digest != definition.Profile.Digest || len(verified.Files) != len(definition.Files) {
		return nil, errors.New("installed workflow bytes or identity do not match capture")
	}
	verified.Origin = definition.Origin
	verified.StackFresh = definition.StackProfile != nil
	definition = verified
	if err := admitDenySelections(o, definition.Profile); err != nil {
		return nil, err
	}
	total := len(definition.Origin.TeamConfig)
	for _, raw := range definition.Files {
		total += len(raw)
	}
	if total > teamsource.MaxSnapshotBytes {
		return nil, errors.New("workflow and team.config raw capture exceed bounds")
	}
	// Check serialization before definition retention or graph/provider execution.
	raw, err := json.Marshal(definition.Files)
	if err != nil {
		return nil, err
	}
	if len(raw) > 16<<20 {
		return nil, errors.New("workflow serialized files exceed 16 MiB capture limit")
	}
	return definition, nil
}

// repinAtNodeBoundary moves a running instance onto the installed graph when
// its next graph dispatch enters a node, so a deploy that changes a graph does
// not strand the task on the old one. It acts only on a dispatch, only when
// the installed topology differs or the retained graph no longer restores, and
// never while a node attempt executes. A node the new graph lacks continues at
// the new graph's start. It returns nil when the retained pin stays.
func repinAtNodeBoundary(ctx context.Context, o Options, req Request, session store.Session, repo store.Repo, workflow agent.Workflow, specs graphexec.Registry, saved store.WorkflowCapture, restoreErr error) *teamsource.WorkflowDefinition {
	if !store.IsGraphTrigger(req.Trigger.CommentID) || saved.TriggerID == req.Trigger.CommentID || o.WorkflowSource == nil {
		return nil
	}
	keep := func(reason string, err error) *teamsource.WorkflowDefinition {
		if o.Logger != nil {
			o.Logger.WarnContext(ctx, "retained workflow graph kept", "workflow", workflow, "instance", saved.InstanceID, "reason", reason, "error", errors.Join(restoreErr, err))
		}
		return nil
	}
	installed, err := installedWorkflow(ctx, o, session, repo, workflow, specs)
	if err != nil {
		return keep("installed workflow unavailable", err)
	}
	topology, err := graphexec.SemanticDigest(installed.Profile)
	if err != nil {
		return keep("installed topology unavailable", err)
	}
	if restoreErr == nil && topology == saved.TopologyDigest {
		return nil
	}
	instance, err := o.DB.GetGraphInstance(ctx, saved.InstanceID)
	if err != nil {
		return keep("instance unavailable", err)
	}
	node := instance.CurrentNode
	if _, ok := installed.Profile.Node(node); !ok {
		node = installed.Profile.Start
	}
	files, err := json.Marshal(installed.Files)
	if err != nil {
		return keep("capture unavailable", err)
	}
	_, err = o.DB.RepinGraphDispatch(ctx, store.GraphRepin{SessionID: req.SessionID, TriggerID: req.Trigger.CommentID, Team: installed.Profile.Team, Path: workflowGraphPath(installed), Digest: installed.Profile.Digest, TeamSnapshotDigest: installed.Digest, ProfileVersion: installed.Profile.ProfileVersion, Node: node, ContentDigest: installed.Digest, TopologyDigest: topology, Files: files, Provenance: store.WorkflowProvenance(installed.Origin)})
	if err != nil {
		return keep("repin refused", err)
	}
	if o.Logger != nil {
		o.Logger.InfoContext(ctx, "workflow moved to the installed graph at the next node", "workflow", workflow, "instance", instance.ID, "from", instance.CurrentNode, "to", node)
	}
	return installed
}

// errObsoleteRetainedGraph marks a retained graph that no longer validates
// against the current action registry, as after a graph rework.
var errObsoleteRetainedGraph = errors.New("retained graph no longer validates against the current factory")

// supersedesObsoleteCapture reports whether an obsolete retained graph gives
// way to a successor on the installed graph. Only a fresh owner comment can
// do that, never a graph dispatch or a replay of the capture's own trigger,
// and only for workflows without code delivery; admission still refuses while
// the old instance has an active attempt or an unsent comment.
func supersedesObsoleteCapture(req Request, saved store.WorkflowCapture, workflow agent.Workflow, cause error) bool {
	if !errors.Is(cause, errObsoleteRetainedGraph) {
		return false
	}
	if req.Trigger.CommentID < 1 || store.IsFactoryTrigger(req.Trigger.CommentID) || store.IsGraphTrigger(req.Trigger.CommentID) || saved.TriggerID == req.Trigger.CommentID {
		return false
	}
	switch workflow {
	case agent.WorkflowResearch, agent.WorkflowSpike, agent.WorkflowDoctor:
		return true
	}
	return false
}

func restoreWorkflow(ctx context.Context, db *store.DB, saved store.WorkflowCapture, workflow agent.Workflow, specs graphexec.Registry) (*teamsource.WorkflowDefinition, error) {
	fail := func(e error) (*teamsource.WorkflowDefinition, error) {
		return nil, fmt.Errorf("refuse retained %s capture %d; original work preserved: %w", workflow, saved.ID, e)
	}
	instance, err := db.GetGraphInstance(ctx, saved.InstanceID)
	if err != nil {
		return fail(err)
	}
	pin, err := db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return fail(err)
	}
	stored, err := agent.ResolveWorkflow(agent.Workflow(pin.Workflow), agent.Mode(pin.Mode))
	if err != nil || stored != workflow {
		return fail(errors.New("retained workflow identity mismatch"))
	}
	var files map[string][]byte
	if err = json.Unmarshal(saved.Files, &files); err != nil {
		return fail(err)
	}
	total := 0
	for name, raw := range files {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || int64(len(raw)) > teamsource.MaxSourceBytes {
			return fail(errors.New("invalid retained resource path or size"))
		}
		total += len(raw)
		if total > teamsource.MaxSnapshotBytes {
			return fail(errors.New("retained raw capture exceeds bounds"))
		}
	}
	graphFile := saved.Provenance.GraphFile
	team := saved.Provenance.Team
	if saved.Provenance.Kind == "" {
		graphFile = path.Base(pin.Path)
		team = pin.Team
	}
	if dot, found := files[graphFile]; found {
		if profile, parseErr := graphexec.ParseProfile(dot); parseErr == nil {
			if invalid := graphexec.Validate(profile, specs); invalid != nil {
				return fail(errors.Join(errObsoleteRetainedGraph, invalid))
			}
		}
	}
	definition, err := teamsource.CaptureWorkflowIdentity(ctx, teamsource.RetainedFiles(files), graphFile, team, workflow, specs)
	if err != nil {
		return fail(err)
	}
	topology, err := graphexec.SemanticDigest(definition.Profile)
	if err != nil {
		return fail(err)
	}
	if definition.Digest != saved.ContentDigest || topology != saved.TopologyDigest || len(definition.Files) != len(files) || pin.Team != team || pin.ProfileVersion != definition.Profile.ProfileVersion {
		return fail(errors.New("retained bytes, digests or contract do not match admission"))
	}
	definition.Origin = teamsource.WorkflowOrigin(saved.Provenance)
	if definition.StackProfile != nil {
		if err := validateStackHost(definition.StackProfile.Effective.Requirements); err != nil {
			return fail(err)
		}
	}
	// Equivalent-topology launches retain the foundation graph identity.
	definition.Profile.Digest = pin.Digest
	return definition, nil
}

func admitStackProfile(ctx context.Context, o Options, session store.Session, repo store.Repo, definition *teamsource.WorkflowDefinition) error {
	if o.Git == nil {
		return errors.New("stack.revision: repository reader unavailable")
	}
	clone, err := o.Git.Open(ctx, repo.Path)
	if err != nil {
		return errors.New("stack.revision: repository cannot be opened")
	}
	ref := o.remote() + "/" + repo.BaseBranch
	if session.Branch != "" {
		if _, err := clone.RevParse(ctx, "refs/heads/"+session.Branch, git.RevParseOptions{}); err == nil {
			ref = "refs/heads/" + session.Branch
		}
	}
	revision, err := clone.RevParse(ctx, ref, git.RevParseOptions{})
	if err != nil {
		return errors.New("stack.revision: admitted repository revision unavailable")
	}
	override, err := clone.ReadStackOverrides(ctx, revision)
	if err != nil {
		return err
	}
	resolved, err := config.ResolveStackProfile(definition.StackProfile.BaseBytes, override)
	if err != nil {
		return err
	}
	if err := validateStackHost(resolved.Effective.Requirements); err != nil {
		return err
	}
	guidance, err := teamsource.CaptureStackGuidance(ctx, teamsource.RetainedFiles(definition.StackPackageFiles), resolved.Effective)
	if err != nil {
		return err
	}
	return teamsource.AttachStackProfile(ctx, definition, resolved, revision, guidance)
}

func validateStackHost(requirements config.StackRequirements) error {
	if len(requirements.OS) != 0 && !slices.Contains(requirements.OS, runtime.GOOS) {
		return errors.New("stack.requirements.os: incompatible host")
	}
	if len(requirements.Arch) != 0 && !slices.Contains(requirements.Arch, runtime.GOARCH) {
		return errors.New("stack.requirements.arch: incompatible host")
	}
	for i, name := range requirements.Executables {
		if _, err := config.ResolveExecutable("stack.requirements", name, os.Getenv("PATH")); err != nil {
			return fmt.Errorf("stack.requirements.executables[%d]: required host executable unavailable", i)
		}
	}
	return nil
}

// ValidateTeamWorkflows validates every map entry against factory registries.
func ValidateTeamWorkflows(ctx context.Context, source fs.FS, workflows map[string]string) error {
	return validateMappedWorkflows(ctx, source, workflows)
}

func capturedImplement(ctx context.Context, o Options, req Request) (*teamsource.WorkflowDefinition, error) {
	specs, err := ImplementSpecs()
	if err != nil {
		return nil, err
	}
	return capturedWorkflow(ctx, o, req, agent.WorkflowImplement, specs)
}
func capturedValidate(ctx context.Context, o Options, req Request) (*teamsource.WorkflowDefinition, error) {
	specs, err := ValidateFlowSpecs()
	if err != nil {
		return nil, err
	}
	return capturedWorkflow(ctx, o, req, agent.WorkflowValidate, specs)
}

func retainedAdmission(ctx context.Context, db *store.DB, req Request, instance store.GraphInstance, workflow string) store.WorkflowAdmission {
	// The exact capture has just been loaded and validated under the task lock.
	saved, err := db.WorkflowCaptureForAdmission(ctx, req.SessionID, req.Trigger.CommentID, workflow)
	if err != nil {
		return store.WorkflowAdmission{Instance: instance}
	}
	return store.WorkflowAdmission{Instance: instance, LaunchID: saved.ID}
}

func workflowGraphPath(d *teamsource.WorkflowDefinition) string {
	if d.Origin.GraphPath != "" {
		return d.Origin.GraphPath
	}
	workflow, _ := agent.ResolveWorkflow(d.Profile.Workflow, d.Profile.Mode)
	return string(workflow) + "/" + string(workflow) + ".dot"
}

// retainedGraphFile follows the captured graph mapping without opening a package.
func retainedGraphFile(ctx context.Context, db *store.DB, instanceID int64) (string, error) {
	instance, err := db.GetGraphInstance(ctx, instanceID)
	if err != nil {
		return "", err
	}
	pin, err := db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return "", err
	}
	return path.Base(pin.Path), nil
}

// GraphDispatchRunsAgent reports whether a dispatch's node runs an agent in its
// instance's retained graph. A lookup that fails reports true with its error,
// so a caller that cannot classify a step treats it as agent work.
func GraphDispatchRunsAgent(ctx context.Context, db *store.DB, dispatch store.GraphDispatch) (bool, error) {
	raw, err := db.ResearchLaunchFiles(ctx, dispatch.InstanceID)
	if err != nil {
		return true, err
	}
	var files map[string][]byte
	if err := json.Unmarshal(raw, &files); err != nil {
		return true, err
	}
	graphFile, err := retainedGraphFile(ctx, db, dispatch.InstanceID)
	if err != nil {
		return true, err
	}
	dot, found := files[graphFile]
	if !found {
		return true, fmt.Errorf("retained graph %q is absent", graphFile)
	}
	profile, err := graphexec.ParseProfile(dot)
	if err != nil {
		return true, err
	}
	node, found := profile.Node(dispatch.Node)
	if !found {
		return true, fmt.Errorf("node %q is absent from the retained graph", dispatch.Node)
	}
	return node.Action == ResearchAgentAction, nil
}

// workflowRequestError keeps admission and persistence refusals actionable even
// when they happen after capture, while retaining the original wrapped cause.
func workflowRequestError(ctx context.Context, opts Options, req Request, session store.Session, cause error) error {
	if cause == nil {
		return nil
	}
	workflow := req.Workflow
	if workflow == "" {
		workflow, _ = agent.WorkflowForMode(req.Mode)
	}
	repo, err := executionRepository(context.WithoutCancel(ctx), opts.DB, session)
	if err != nil {
		return fmt.Errorf("repository %d requested workflow %s: %w", session.RepoID, workflow, cause)
	}
	return fmt.Errorf("repository %s requested workflow %s: %w", repo.Path, workflow, cause)
}

// ValidateGraphDispatchRecovery checks the interrupted dispatch's exact retained
// instructions with the same registry and integrity checks used at execution.
// It grants no approval and performs no recovery or external effects.
func ValidateGraphDispatchRecovery(ctx context.Context, db *store.DB, dispatch store.GraphDispatch) error {
	saved, err := db.GetWorkflowCapture(ctx, dispatch.LaunchID)
	if err != nil {
		return err
	}
	if saved.InstanceID != dispatch.InstanceID || saved.SessionID != dispatch.SessionID {
		return errors.New("dispatch recovery capture identity mismatch")
	}
	instance, err := db.GetGraphInstance(ctx, dispatch.InstanceID)
	if err != nil {
		return err
	}
	pin, err := db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return err
	}
	workflow, err := agent.ResolveWorkflow(agent.Workflow(pin.Workflow), agent.Mode(pin.Mode))
	if err != nil {
		return err
	}
	builders := map[agent.Workflow]func() (graphexec.Registry, error){agent.WorkflowResearch: ResearchSpecs, agent.WorkflowPlan: PlanSpecs, agent.WorkflowImplement: ImplementSpecs, agent.WorkflowValidate: ValidateFlowSpecs, agent.WorkflowSpike: SpikeSpecs, agent.WorkflowDoctor: DoctorSpecs, agent.WorkflowBug: BugSpecs}
	builder, ok := builders[workflow]
	if !ok {
		return errors.New("dispatch recovery workflow is unsupported")
	}
	specs, err := builder()
	if err != nil {
		return err
	}
	definition, err := restoreWorkflow(ctx, db, saved, workflow, specs)
	if err != nil {
		return err
	}
	if _, ok := definition.Profile.Node(instance.CurrentNode); !ok {
		return errors.New("dispatch recovery node is absent from retained capture")
	}
	return nil
}
