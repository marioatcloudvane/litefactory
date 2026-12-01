// Package codex implements the vendor-neutral agent.Runner contract for the
// OpenAI Codex CLI.
package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/factorylib"
	"github.com/cloudvane/litefactory/internal/naming"
	native "github.com/cloudvane/litefactory/pkg/execution/providers/codex"
)

const (
	logMode = os.FileMode(0o600)
	dirMode = os.FileMode(0o700)
)

// Options configures a Runner.
type Options struct {
	// Instructions is the factory library roles are captured from; nil reads the installed one.
	Instructions  factorylib.Source
	Paths         config.Paths
	GoBuildCaches config.GoBuildCaches
	Codex         config.Codex
	Model         string
	Environ       []string
	Logger        *slog.Logger
	// ThinkingLogs is settings.thinking_logs; none launches codex unchanged.
	ThinkingLogs config.ThinkingLogs
}

// Runner executes the Codex CLI for work and classification requests.
type Runner struct {
	providerObserver agent.ProviderObserver
	instructions     factorylib.Source
	paths            config.Paths
	goBuildCaches    config.GoBuildCaches
	binary           config.Executable
	home             string
	model            atomic.Pointer[string]
	// writable are the operator-configured directories added to the
	// sandbox alongside the worktree, one --add-dir each. Copied at
	// construction so a later mutation of the config cannot change what an
	// in-flight run was launched with.
	writable []string
	// network reports that the operator lifted the sandbox's network ban.
	network bool
	// userConfig reports that the operator let Codex read its own config,
	// which is also what lets the repository's .codex/skills be seen.
	userConfig bool
	timeout    time.Duration
	environ    []string
	logger     *slog.Logger
	// thinkingLogs is settings.thinking_logs. See [Runner.reasoningSummaryArgs].
	thinkingLogs config.ThinkingLogs
}

// Sandbox is the Codex-specific permission payload carried by an agent request.
type Sandbox struct{ Mode string }

// New resolves and validates a Codex runner.
func New(opts Options) (*Runner, error) {
	if opts.Logger == nil {
		return nil, errors.New("invalid codex options: a logger is required")
	}
	if !filepath.IsAbs(opts.Paths.Home()) {
		return nil, fmt.Errorf("invalid codex options: LF_HOME %q must be absolute", opts.Paths.Home())
	}
	if opts.Codex.TimeoutSeconds <= 0 {
		return nil, fmt.Errorf("invalid codex options: timeout must be positive")
	}
	pathValue := envValue(opts.Environ, "PATH")
	if pathValue == "" {
		pathValue = "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	binary, err := opts.Codex.ResolveBinary(pathValue)
	if err != nil {
		return nil, fmt.Errorf("resolve codex binary: %w", err)
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		return nil, fmt.Errorf("invalid codex options: a startup-resolved model is required")
	}
	for _, root := range opts.Codex.WritableRoots {
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("invalid codex options: writable root %q must be absolute", root)
		}
	}
	caches := opts.GoBuildCaches
	if caches.Main == "" {
		var err error
		caches, err = opts.Paths.ResolveGoBuildCaches(config.Settings{})
		if err != nil {
			return nil, err
		}
	}
	if err := caches.Revalidate(""); err != nil {
		return nil, err
	}
	if err := config.ValidateGoCacheEnvironment(opts.Environ); err != nil {
		return nil, err
	}

	r := &Runner{instructions: opts.Instructions, paths: opts.Paths, goBuildCaches: caches, binary: binary, home: opts.Paths.Home(),
		writable: append([]string(nil), opts.Codex.WritableRoots...),
		network:  opts.Codex.NetworkAccess, userConfig: opts.Codex.AllowUserConfig,
		timeout: time.Duration(opts.Codex.TimeoutSeconds) * time.Second,
		environ: append([]string(nil), opts.Environ...), logger: opts.Logger,
		thinkingLogs: opts.ThinkingLogs}
	r.SetModel(model)
	return r, nil
}

// Model is the --model the top-level session launches with now.
func (r *Runner) Model() string {
	if m := r.model.Load(); m != nil {
		return *m
	}
	return ""
}

// SetModel replaces the model later runs launch with; a run already launched
// keeps its own. A configuration reload reaches the runner through it.
func (r *Runner) SetModel(model string) { r.model.Store(&model) }

// Binary returns the resolved Codex executable.
func (r *Runner) Binary() config.Executable { return r.binary }

// Timeout returns the wall-clock limit for an invocation.
func (r *Runner) Timeout() time.Duration { return r.timeout }

// Classify performs a stateless read-only Codex invocation with no writable
// roots and accepts only an exact terminal mode value.
func (r *Runner) Classify(ctx context.Context, req agent.Classification) (agent.Mode, error) {
	if !filepath.IsAbs(req.WorkingDirectory) || strings.TrimSpace(req.Prompt) == "" {
		return "", fmt.Errorf("%w: classifier needs an absolute directory and prompt", agent.ErrInvalidRequest)
	}
	runCtx, cancel := agent.InvocationContext(ctx, r.timeout)
	defer cancel()
	skills, err := r.skillOverrides(ctx, req.WorkingDirectory, nil)
	if err != nil {
		return "", err
	}
	args := native.AdvisoryArguments(r.Model(), []string{"-c", skills})
	var stdout, stderr bytes.Buffer
	if err := native.Buffered(runCtx, r.binary.Path, args, native.Environment(r.environ), req.WorkingDirectory, req.Prompt, &stdout, &stderr); err != nil {
		return "", fmt.Errorf("mode classifier failed: %w", err)
	}
	stream := consume(bytes.NewReader(stdout.Bytes()), io.Discard)
	mode, ok := agent.ParseMode(stream.text)
	if !ok || strings.TrimSpace(stream.text) != string(mode) || !stream.completed || stream.failed {
		return "", fmt.Errorf("mode classifier returned invalid value")
	}
	return mode, nil
}

// ProposeSchedule performs a stateless read-only advisory invocation. It does
// not allocate a normal run, create run artefacts, or attach to a worktree.
func (r *Runner) ProposeSchedule(ctx context.Context, req agent.ScheduleProposalRequest) (agent.ScheduleProposal, error) {
	capture, err := factorylib.CaptureRole(ctx, factorylib.Or(r.instructions, r.paths), factorylib.ScheduleProposalAdvisor)
	if err != nil {
		return agent.ScheduleProposal{}, err
	}
	prompt, err := agent.ScheduleProposalPrompt(string(capture.Instructions()), req)
	if err != nil {
		return agent.ScheduleProposal{}, err
	}
	runCtx, cancel := agent.InvocationContext(ctx, r.timeout)
	defer cancel()
	args := native.AdvisoryArguments(r.Model(), nil)
	var stdout, stderr bytes.Buffer
	if err := native.Buffered(runCtx, r.binary.Path, args, native.Environment(r.environ), filepath.Dir(r.binary.Path), prompt, &stdout, &stderr); err != nil {
		return agent.ScheduleProposal{}, fmt.Errorf("schedule advisor failed: %w", err)
	}
	stream := consume(bytes.NewReader(stdout.Bytes()), io.Discard)
	if !stream.completed || stream.failed {
		return agent.ScheduleProposal{}, errors.New("schedule advisor returned no successful terminal result")
	}
	proposal, err := agent.ParseScheduleProposal(stream.text)
	if err != nil {
		return agent.ScheduleProposal{}, fmt.Errorf("schedule advisor returned invalid proposal: %w", err)
	}
	return proposal, nil
}

// CheckAccess performs a stateless read-only access check with the same shape
// as [Runner.ProposeSchedule]: no run, run artefacts or worktree. It is
// bounded by [agent.AccessCheckTimeout], not by r.timeout. A blank req.Role
// is refused: the role is the linked team's access/access-classifier.md.
func (r *Runner) CheckAccess(ctx context.Context, req agent.AccessCheckRequest) (agent.AccessCheckResult, error) {
	role := req.Role
	if strings.TrimSpace(role) == "" {
		return agent.AccessCheckResult{}, agent.ErrAccessRoleMissing
	}
	prompt, err := agent.AccessCheckPrompt(role, req)
	if err != nil {
		return agent.AccessCheckResult{}, err
	}
	runCtx, cancel := agent.InvocationContext(ctx, agent.AccessCheckTimeout)
	defer cancel()
	args := native.AdvisoryArguments(r.Model(), nil)
	var stdout, stderr bytes.Buffer
	if err := native.Buffered(runCtx, r.binary.Path, args, native.Environment(r.environ), filepath.Dir(r.binary.Path), prompt, &stdout, &stderr); err != nil {
		return agent.AccessCheckResult{}, fmt.Errorf("access check failed: %w", err)
	}
	stream := consume(bytes.NewReader(stdout.Bytes()), io.Discard)
	if !stream.completed || stream.failed {
		return agent.AccessCheckResult{}, errors.New("access check returned no successful terminal result")
	}
	result, err := agent.ParseAccessCheck(stream.text)
	if err != nil {
		return agent.AccessCheckResult{}, fmt.Errorf("access check returned invalid answer: %w", err)
	}
	result.Model = r.Model()
	if result.Model == "" {
		result.Model = "codex"
	}
	return result, nil
}

// ProposeConflictResolution performs a stateless read-only advisory
// invocation, mirroring [Runner.ProposeSchedule]'s shape exactly (US-11): no
// worktree and no run artefacts, so it cannot become an ordinary coding
// workflow. It is bounded by r.timeout — its own deadline, distinct from the
// turn's ambient context and from any git budget already in play for this
// turn (see internal/turn's attemptConflictSuggestion, which passes ctx
// through unbounded on purpose).
func (r *Runner) ProposeConflictResolution(ctx context.Context, req agent.ConflictResolutionRequest) (agent.ConflictResolution, error) {
	capture, err := factorylib.CaptureRole(ctx, factorylib.Or(r.instructions, r.paths), factorylib.MergeConflictAdvisor)
	if err != nil {
		return agent.ConflictResolution{}, err
	}
	prompt, err := agent.ConflictResolutionPrompt(string(capture.Instructions()), req)
	if err != nil {
		return agent.ConflictResolution{}, err
	}
	runCtx, cancel := agent.InvocationContext(ctx, r.timeout)
	defer cancel()
	args := native.AdvisoryArguments(r.Model(), nil)
	stdout, stderr := agent.ConflictOutputBuffers()
	if err := native.Buffered(runCtx, r.binary.Path, args, native.Environment(r.environ), filepath.Dir(r.binary.Path), prompt, stdout, stderr); err != nil {
		return agent.ConflictResolution{}, fmt.Errorf("conflict advisor failed: %w", err)
	}
	if stdout.Exceeded || stderr.Exceeded {
		return agent.ConflictResolution{}, errors.New("conflict advisor output exceeds 1 MiB")
	}
	stream := consume(bytes.NewReader(stdout.Bytes()), io.Discard)
	if !stream.completed || stream.failed {
		return agent.ConflictResolution{}, errors.New("conflict advisor returned no successful terminal result")
	}
	resolution, err := agent.ParseRegionConflictResolution(stream.text, req)
	if err != nil {
		return agent.ConflictResolution{}, fmt.Errorf("conflict advisor returned invalid resolution: %w", err)
	}
	return resolution, nil
}

// Run executes one ordinary coding-agent request.
func (r *Runner) Run(ctx context.Context, req agent.Request) (result *agent.RunResult, runErr error) {
	defer func() { r.providerObserver.Observe(ctx, req, result, runErr) }()
	req.DenyPolicy = req.DenyPolicy.Clone()
	policy, err := compileDenyPolicy(req.DenyPolicy)
	if err != nil {
		return nil, err
	}
	if err := agent.VerifyRequestDelivery(ctx, req); err != nil {
		return nil, err
	}
	if req.Invocation == agent.InvocationGraphNode && req.Delivery != nil {
		for _, name := range []string{"main-instructions.md", "roles/" + req.Delivery.MainRole + ".toml"} {
			if _, ok := req.Delivery.RenderedFiles[name]; !ok {
				return nil, agent.DeliveryRefusal(req, fmt.Errorf("missing Codex native resource: %s", name))
			}
		}
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(req.WorktreePath) {
		return nil, fmt.Errorf("%w: worktree path must be absolute", agent.ErrInvalidRequest)
	}
	if st, err := os.Stat(req.WorktreePath); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%w: worktree %s is not a directory", agent.ErrInvalidRequest, req.WorktreePath)
	}

	p, ok := req.Permissions.Payload.(Sandbox)
	if !ok || p.Mode == "" {
		return nil, fmt.Errorf("%w: codex permissions require a sandbox", agent.ErrInvalidRequest)
	}
	sandbox := p.Mode
	// The mode's profile chose the sandbox; the runner only refuses a value
	// Codex does not know.
	if sandbox != "read-only" && sandbox != "workspace-write" {
		return nil, fmt.Errorf("%w: unsupported codex sandbox %q", agent.ErrInvalidRequest, sandbox)
	}
	runCtx, cancel := agent.InvocationContext(ctx, r.timeout)
	defer cancel()
	release, err := r.acquireDenyLease(runCtx, req)
	if err != nil {
		if policy != nil {
			return nil, denyPolicyError(req.DenyPolicy, err.Error())
		}
		return nil, err
	}
	defer release()
	logPath, err := naming.RunLogPath(r.home, req.Ref, req.RunOrdinal)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), dirMode); err != nil {
		return nil, err
	}
	//nolint:gosec // logPath is derived from validated LF_HOME, task ref and run ordinal.
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, logMode)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	args, err := r.args(req, sandbox)
	if err != nil {
		return nil, err
	}
	if req.Delivery != nil {
		selected := make([]string, 0, len(req.Delivery.Skills))
		for _, skill := range req.Delivery.Skills {
			selected = append(selected, filepath.Join(req.Delivery.Root, skill))
		}
		overrides, err := r.skillOverrides(ctx, req.WorktreePath, selected)
		if err != nil {
			return nil, err
		}
		// Overrides must precede the resume subcommand and its positional id.
		args = append([]string{args[0], "-c", overrides}, args[1:]...)
	}
	stackEnv, err := req.StackEnvironment(native.Environment(r.environ))
	if err != nil {
		return nil, err
	}
	var selected *selectedLaunch
	if policy != nil {
		selected, args, stackEnv, err = r.prepareSelectedLaunch(runCtx, req, policy, sandbox, args, stackEnv)
		if err != nil {
			return nil, err
		}
	}
	startLocation := machineLocation()
	collector := newUsageCollector(runCtx, req)
	if selected != nil {
		collector.prepareRolloutsFromRoot(filepath.Join(selected.canonical, "sessions"))
	} else {
		collector.prepareRollouts(stackEnv)
	}
	var stream streamState
	var sessionLeaseErr error
	var nativeRelease func()
	defer func() {
		if nativeRelease != nil {
			nativeRelease()
		}
	}()
	observeSession := func(line []byte) {
		if req.Invocation != agent.InvocationGraphNode || sessionLeaseErr != nil {
			return
		}
		var event struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "thread.started" || event.ThreadID == "" || event.ThreadID == req.Session.Resume || nativeRelease != nil {
			return
		}
		adoptCtx, adoptCancel := context.WithTimeout(runCtx, 100*time.Millisecond)
		nativeRelease, sessionLeaseErr = r.acquireNativeDenyLease(adoptCtx, event.ThreadID)
		adoptCancel()
		if sessionLeaseErr != nil {
			cancel()
		}
	}
	if r.goBuildCaches.Main != "" {
		cache := r.goBuildCaches.Main
		if sandbox == "read-only" {
			cache = r.goBuildCaches.Reviewer
		}
		if err := config.ValidateGoCacheEnvironment(stackEnv); err != nil {
			return nil, err
		}
		stackEnv = managedCacheEnv(stackEnv, cache)
	}
	capture, err := native.Execute(runCtx, native.Prepared{Binary: r.binary.Path, Arguments: args, Environment: stackEnv, Directory: req.WorktreePath, Prompt: req.Prompt, Logger: r.logger, CleanupTree: selected != nil,
		BeforeLaunch: func(ctx context.Context) error {
			if err := agent.VerifyRequestDelivery(ctx, req); err != nil {
				return err
			}
			if selected != nil {
				if err := selected.verify(); err != nil {
					return denyPolicyError(req.DenyPolicy, err.Error())
				}
				canonical, err := r.denyCanonicalHome()
				if err != nil {
					return denyPolicyError(req.DenyPolicy, err.Error())
				}
				if canonical != selected.canonical {
					return denyPolicyError(req.DenyPolicy, "canonical state target changed before launch")
				}
				if err := r.checkSelectedConfiguration(ctx, req, stackEnv, args, policy.DisableDelegation); err != nil {
					return denyPolicyError(req.DenyPolicy, err.Error())
				}
				if err := selected.verify(); err != nil {
					return denyPolicyError(req.DenyPolicy, err.Error())
				}
			}
			return nil
		},
		Consume: func(stdout io.Reader) { stream = consumeUsageObserved(stdout, logFile, collector, observeSession) },
		OnStarted: func() {
			r.logger.Info("coding agent started", "agent", "codex", "task", req.Ref.String(), "run", req.RunOrdinal,
				"binary", r.binary.Path, "sandbox", sandbox, "tool_profile", req.Permissions.Profile)
		}})
	if err != nil {
		collector.finish()
		return nil, err
	}
	if selected != nil && capture.ExitCode == 0 && capture.WaitError != nil {
		collector.finish()
		return nil, fmt.Errorf("codex selected process cleanup failed: %w", capture.WaitError)
	}
	if sessionLeaseErr != nil {
		collector.finish()
		return nil, fmt.Errorf("codex native session identity conflicts with an active attempt: %w", sessionLeaseErr)
	}
	started, finished, exitCode := capture.StartedAt, capture.FinishedAt, capture.ExitCode
	result = &agent.RunResult{ExitCode: exitCode, SessionID: req.Session.Ref, ResumeToken: stream.threadID,
		LogPath: logPath, Command: append([]string{r.binary.Path}, args...), Model: r.Model(),
		ResultText: stream.text, IsError: stream.failed, HasResult: stream.completed,
		Events: stream.events, Malformed: stream.malformed, LongestLine: stream.longest,
		Stderr: capture.Stderr, StreamError: stream.err, StartedAt: started, FinishedAt: finished,
		Duration: finished.Sub(started), Usage: collector.finish()}
	classifyOutcome(result, stream, ctx.Err(), runCtx.Err(), r.timeout)
	if ctx.Err() == nil && runCtx.Err() == nil && stream.failed && !stream.completed {
		result.Interruption = quotaInterruption(stream.quotaMessage, started, finished, startLocation, machineLocation())
		if result.Interruption != nil {
			result.Transient = nil
			result.Outcome, result.Reason, result.HasResult = agent.OutcomeInterrupted, "session quota limit reached", true
		}
	}
	if result.Outcome == agent.OutcomeFailed && ctx.Err() == nil && runCtx.Err() == nil {
		result.ProviderFailure = stream.providerFailure
	}
	if result.Transient != nil {
		result.Transient.Model = r.Model()
		if req.Delivery != nil && req.Delivery.MainRole != "" {
			result.Transient.Model = req.Delivery.MainModel
		}
	}
	r.logger.Info("coding agent finished", "agent", "codex", "outcome", result.Outcome.String(), "events", result.Events, "log_path", logPath)
	if result.Transient == nil && req.Path.Resuming() && result.Outcome == agent.OutcomeFailed && !stream.turnStarted && exitCode > 0 {
		return result, fmt.Errorf("%w: codex thread %s", agent.ErrSessionNotResumable, req.Session.Resume)
	}
	_ = capture.WaitError // ProcessState and stream provide the stable classification.
	return result, nil
}

// classifyOutcome keeps process/context precedence separate from JSONL parsing so
// completion racing with cancellation can be checked without timing a subprocess.
func classifyOutcome(result *agent.RunResult, stream streamState, callerErr, runErr error, timeout time.Duration) {
	switch {
	case result.ExitCode == 0 && stream.completed && !stream.failed:
		result.Outcome = agent.OutcomeSucceeded
	case callerErr != nil:
		result.Outcome, result.Reason, result.ExitCode = agent.OutcomeAbandoned, "abandoned: caller cancelled the run", agent.SignalExitCode
	case errors.Is(runErr, context.DeadlineExceeded):
		result.Outcome, result.Reason, result.ExitCode = agent.OutcomeTimedOut, fmt.Sprintf("timed out after %s", timeout), agent.SignalExitCode
	case stream.failed:
		result.Outcome, result.Reason = agent.OutcomeFailed, "coding agent reported turn.failed"
		if stream.failureDetail != "" {
			result.Reason += ": " + stream.failureDetail
		}
	case result.ExitCode == 0:
		result.Outcome, result.Reason = agent.OutcomeNoResult, "coding agent exited 0 without a turn.completed event"
	default:
		result.Outcome, result.Reason = agent.OutcomeFailed, fmt.Sprintf("coding agent exited with status %d", result.ExitCode)
	}
	if result.Outcome == agent.OutcomeFailed && stream.failed && !stream.completed {
		result.Transient = agent.ProviderCapacity(stream.failureDetail)
		if result.Transient != nil {
			result.Reason = result.Transient.Cause
		}
	}
	// No stdout events is deliberately conservative: once the agent emits a
	// stream, quoted tool output cannot establish a startup failure. Neither
	// generated text nor an isolated permission warning is diagnostic authority.
	if result.Outcome == agent.OutcomeFailed && result.ExitCode > 0 && stream.events == 0 &&
		!stream.turnStarted && !stream.completed && !stream.failed && startupPermissionFailure(result.Stderr) {
		result.Diagnostic = "Codex could not initialize its in-process app-server. A sandbox restriction is possible; " +
			"nested Codex in a managed run has a known initialization limitation, but this error does not establish nesting. " +
			"Use externally captured fixtures with provenance under docs/agent-evidence-capture.md; " +
			"see docs/codex-initialization-troubleshooting.md."
	}
	if result.Outcome == agent.OutcomeFailed && result.ExitCode > 0 && stream.events == 0 &&
		!stream.turnStarted && !stream.completed && !stream.failed && startupMCPFailure(result.Stderr) {
		result.Diagnostic = "Codex could not initialize required MCP servers. Check the retained stderr in the run metadata for the server error; the missing shared final result is a consequence of startup failure."
	}
}

func startupMCPFailure(stderr string) bool {
	const direct = "Error: required MCP servers failed to initialize: "
	const thread = "Error: thread/start: thread/start failed: error creating thread: Fatal error: Failed to initialize session: required MCP servers failed to initialize: "
	for line := range strings.SplitSeq(stderr, "\n") {
		if (strings.HasPrefix(line, direct) && len(strings.TrimSpace(line)) > len(direct)) ||
			(strings.HasPrefix(line, thread) && len(strings.TrimSpace(line)) > len(thread)) {
			return true
		}
	}
	return false
}

func startupPermissionFailure(stderr string) bool {
	const signature = "Error: failed to initialize in-process app-server client: Operation not permitted (os error 1)"
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.TrimSuffix(line, "\r") == signature {
			return true
		}
	}
	return false
}

func (r *Runner) args(req agent.Request, sandbox string) ([]string, error) {
	var args []string
	// Dropping this is what lets the repository's .codex/skills reach the
	// model, at the cost of Codex also reading the operator's own
	// config.toml — one flag, both effects. See config.Codex.AllowUserConfig.
	ignoreUserConfig := !r.userConfig || req.Delivery != nil
	if req.Mode == "validate" {
		// Validate keeps the shell, like the Bug analyst: the prompt withholds
		// retained snapshot bodies and lists their paths, and the shell is
		// Codex's only way to read them. The read-only sandbox enforced in Run
		// prevents writes, and the Validate contract forbids running anything
		// but file reads. Delegation stays disabled.
		args = append(args, "-c", "features.multi_agent=false")
	}
	// Additive-only: a launch with no MCP registration produces no overrides
	// here and this invocation is unchanged from before this encoding existed.
	mcpArgs, err := r.mcpOverrides(req.MCPLaunch, ignoreUserConfig)
	if err != nil {
		return nil, err
	}
	args = append(args, mcpArgs...)
	if req.Delivery != nil {
		args = append(args, "--strict-config")
		if req.Delivery.MainRole != "" {
			instructions, err := mainInstructionOverride(req.Delivery.Root, req.Delivery.Skills)
			if err != nil {
				return nil, agent.DeliveryRefusal(req, fmt.Errorf("%w: %w", agent.ErrInvalidRequest, err))
			}
			args = append(args, "-c", instructions)
			// An Implement story worker hands independent tasks and test runs
			// to subagents; every other main role works alone.
			if req.Mode != string(agent.ModeImplement) {
				args = append(args, "-c", "features.multi_agent=false")
			}
		} else {
			for _, role := range req.Delivery.Roles {
				args = append(args, "-c", "agents."+role+".description="+strconv.Quote("Selected mode specialist; consult the mode roster."), "-c", "agents."+role+".config_file="+strconv.Quote(filepath.Join(req.Delivery.Root, "roles", role+".toml")))
			}
		}
	}
	roots := append([]string(nil), r.writable...)
	if r.goBuildCaches.Main != "" {
		if err := r.goBuildCaches.Revalidate(req.WorktreePath); err != nil {
			return nil, err
		}
		cache := r.goBuildCaches.Main
		if sandbox == "read-only" {
			cache = r.goBuildCaches.Reviewer
		}
		if sandbox != "read-only" {
			roots = append(roots, cache)
		}
	}
	if req.SubmissionRoot != "" {
		roots = append(roots, req.SubmissionRoot)
	}
	model := r.Model()
	if req.Delivery != nil && req.Delivery.MainRole != "" {
		model = req.Delivery.MainModel
	}
	if req.Model != "" {
		model = req.Model
	}
	thinking := req.Thinking
	if thinking == "" && req.Delivery != nil {
		thinking = req.Delivery.MainThinking
	}
	if err := config.ValidateThinking(config.KindCodex, model, thinking); err != nil {
		return nil, err
	}
	summary := ""
	switch r.thinkingLogs {
	case config.ThinkingLogsSummarized:
		summary = "concise"
	case config.ThinkingLogsFull:
		summary = "detailed"
	}
	session := ""
	if req.Path.Resuming() {
		session = req.Session.Resume
	}
	permission := &native.Sandbox{Mode: sandbox}
	network := r.network
	if sandbox == "read-only" && r.goBuildCaches.Reviewer != "" {
		// --add-dir is ignored by native read-only mode. A named profile preserves
		// read-only worktree access while granting only the reviewer cache writes.
		permission = nil
		roots = nil
		network = false
		args = append(args, "-c", `default_permissions="factory_reviewer"`, "-c", `permissions.factory_reviewer.filesystem={"/"="read",`+strconv.Quote(r.goBuildCaches.Reviewer)+`="write"}`, "-c", `permissions.factory_reviewer.network.enabled=false`)
	}
	return native.Arguments(native.Options{AllowUserConfig: !ignoreUserConfig || req.DenyPolicy.Selected(), LoadRules: req.DenyPolicy.Selected(), Permission: permission, ExtraArgs: args, WritableRoots: roots, NetworkAccess: network, Model: model, Effort: string(thinking), ReasoningSummary: summary}, session), nil
}

// reasoningSummary maps the factory setting to the native summary selection.
func (r *Runner) reasoningSummary() string {
	switch r.thinkingLogs {
	case config.ThinkingLogsSummarized:
		return "concise"
	case config.ThinkingLogsFull:
		return "detailed"
	}
	return ""
}

// InstructionIdentity is part of the retained effective bundle identity.
func (r *Runner) InstructionIdentity() string { return r.Model() }

type streamState struct {
	threadID, text, failureDetail  string
	quotaMessage                   string
	providerFailure                agent.ProviderClass
	events, malformed, longest     int
	turnStarted, completed, failed bool
	err                            error
}

func fromNative(s native.Stream) streamState {
	return streamState{threadID: s.ThreadID, text: s.Text, failureDetail: s.FailureDetail, quotaMessage: s.QuotaMessage, events: s.Events, malformed: s.Malformed, longest: s.Longest, turnStarted: s.TurnStarted, completed: s.Completed, failed: s.Failed, err: s.Err}
}
func (s streamState) native() native.Stream {
	return native.Stream{ThreadID: s.threadID, Text: s.text, FailureDetail: s.failureDetail, QuotaMessage: s.quotaMessage, Events: s.events, Malformed: s.malformed, Longest: s.longest, TurnStarted: s.turnStarted, Completed: s.completed, Failed: s.failed, Err: s.err}
}
func consume(src io.Reader, sink io.Writer) streamState { return consumeUsage(src, sink, nil) }
func consumeUsage(src io.Reader, sink io.Writer, collector *usageCollector) streamState {
	return consumeUsageObserved(src, sink, collector, nil)
}
func consumeUsageObserved(src io.Reader, sink io.Writer, collector *usageCollector, observer func([]byte)) streamState {
	class := agent.ProviderUnknown
	out := fromNative(native.Consume(src, sink, func(line []byte) {
		collector.observe(line)
		if observer != nil {
			observer(line)
		}
		class = providerLineClass(class, line)
	}))
	out.providerFailure = class
	return out
}
func providerLineClass(previous agent.ProviderClass, line []byte) agent.ProviderClass {
	var event struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &event) == nil && (event.Type == "turn.failed" || event.Type == "error" || event.Type == "turn.completed") {
		return agent.ProviderEventClass(line)
	}
	return previous
}
func (s *streamState) consumeLine(line []byte) {
	n := s.native()
	n.ConsumeLine(line)
	class := s.providerFailure
	class = providerLineClass(class, line)
	*s = fromNative(n)
	s.providerFailure = class
}

func envValue(env []string, name string) string {
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == name {
			return v
		}
	}
	return ""
}
