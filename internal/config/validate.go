package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// Bounds enforced on numeric configuration. Out of range is a startup error,
// never a silent clamp: a daemon that quietly ignored the interval it was
// given would be discovered as "it feels slow", months later.
const (
	// MinPollIntervalMinutes and MaxPollIntervalMinutes bound the fallback
	// discovery poll interval. Webhooks are the fast path; the poll is the
	// safety net, so it may be long but never longer than three hours.
	MinPollIntervalMinutes = 1
	MaxPollIntervalMinutes = 180
	// MaxWebhookSweepMinutes bounds the safety sweep of a repository with a
	// healthy webhook to one day; MaxWebhookHealthyMinutes the healthy window
	// to one week.
	MaxWebhookSweepMinutes   = 1440
	MaxWebhookHealthyMinutes = 10080
	// MinMaxConcurrentRuns and MaxMaxConcurrentRuns bound how many runs may be
	// in flight at once (D2, AC-PAR-6.1). The floor is 1 because the serial
	// daemon litefactory was before this key existed has to stay expressible —
	// it is the setting an operator falls back to when concurrency is
	// suspected. The ceiling of 16 is a guard against a typed extra digit
	// rather than a measured limit: every slot is a claude process with a
	// worktree of its own, so 160 would exhaust the machine long before it
	// exhausted the GitHub budget, and refusing it at startup is cheaper than
	// discovering it at the third tick.
	MinMaxConcurrentRuns = 1
	MaxMaxConcurrentRuns = 16
	// MinClaudeTimeoutSeconds and MaxClaudeTimeoutSeconds bound the hard
	// wall-clock kill for one run.
	MinWorkerTimeoutSeconds = 60
	MaxWorkerTimeoutSeconds = 86400
	MinClaudeTimeoutSeconds = 60
	MaxClaudeTimeoutSeconds = 86400
	// MinWorktreeRetainDays and MaxWorktreeRetainDays bound the retention
	// window. Nothing acts on it at M0 (D-5, AC-3.26); it is validated so the
	// value is already trustworthy when the sweep lands.
	MinWorktreeRetainDays = 1
	MaxWorktreeRetainDays = 3650
	// MinMinFreeDiskGB and MaxMinFreeDiskGB bound the low-disk guard; 0
	// disables it.
	MinMinFreeDiskGB = 0
	MaxMinFreeDiskGB = 10000
	// MinDeployBackupKeep and MaxDeployBackupKeep bound how many newest
	// pre-deploy database backups the daily housekeeping keeps.
	MinDeployBackupKeep = 1
	MaxDeployBackupKeep = 100
	// MinLogRetainDays and MaxLogRetainDays bound how long rotated global log
	// files are kept before the daily housekeeping deletes them.
	MinLogRetainDays = 1
	MaxLogRetainDays = 3650
	// MinArchiveRetainDays and MaxArchiveRetainDays bound how long archive files
	// and the run logs they cover are kept before the daily sweep expires them.
	MinArchiveRetainDays = 1
	MaxArchiveRetainDays = 3650
	// MinPayloadRetainDays and MaxPayloadRetainDays bound payload retention.
	MinPayloadRetainDays = 1
	MaxPayloadRetainDays = 3650
	// MinAttachmentBytes and MaxAttachmentBytes bound each of the three
	// attachment size ceilings (US-5): image, document and total. The floor
	// rules out a zero or negative ceiling that would make ingestion refuse
	// every attachment while still reporting attachments: true; the 200 MiB
	// ceiling is a guard against a typed extra digit rather than a measured
	// limit, well above the 25 MiB total default.
	MinAttachmentBytes = 1024
	MaxAttachmentBytes = 200 * 1024 * 1024
	// MinAttachmentMaxCount and MaxAttachmentMaxCount bound the number of
	// attachments ingested for one turn (US-5).
	MinAttachmentMaxCount = 1
	MaxAttachmentMaxCount = 100
	// MinAutoSyncMaxBehind is the only floor on
	// [Settings.AutoSyncMaxBehind]: 0, meaning no cap. There is deliberately
	// no ceiling — unlike the other bounds in this block, a distance-behind
	// cap has no upper value a typed extra digit could sensibly guard
	// against. A negative value is rejected outright rather than clamped to
	// this floor (US-8, CFG-6).
	MinAutoSyncMaxBehind = 0
	// MinConflictProposalTTLHours and MaxConflictProposalTTLHours bound how
	// long a conflict-resolution proposal stays pending before it expires
	// (US-11). The floor rules out a zero or negative TTL that would expire
	// a proposal before it could ever be read; the ceiling of 720 hours
	// (30 days) is a guard against a typed extra digit, not a measured
	// limit.
	MinConflictProposalTTLHours = 1
	MaxConflictProposalTTLHours = 720
	// MinConflictContentMaxBytes and MaxConflictContentMaxBytes bound the
	// total conflicting content sent to the model in one blocked merge
	// (US-11). The floor is small but non-zero, so a low value still
	// admits at least a trivial conflict rather than excluding everything;
	// the 1 MiB ceiling is a guard against a typed extra digit, not a
	// measured limit — conflicting source files are small compared to the
	// attachment ceilings above.
	MinConflictContentMaxBytes = 256
	MaxConflictContentMaxBytes = 1024 * 1024
)

var (
	// envVarNameRE matches a POSIX environment variable name. providers.github.token_env
	// holds a name, never a value.
	envVarNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// refComponentRE matches one path component of a git ref.
	refComponentRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// branchNameRE matches a branch name, which may contain slashes.
	branchNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// Validate reports everything wrong with the configuration at once, joined
// into a single error. Reporting one problem per run would mean a user fixes
// four typos in four restarts.
//
// An error containing a [SecretError] — reachable with
// errors.Is(err, ErrLiteralSecret) — must exit 3 (AC-0.9).
func (c *Config) Validate() error {
	var errs []error
	errs = append(errs, validateDenyCatalogue(c.Settings.DenyRules))
	errs = append(errs, c.validateJudge()...)
	errs = append(errs, c.Standards.validate()...)
	if _, err := NormalizeTeamSource(c.Settings.TeamSource); c.Settings.TeamSource != "" && err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, c.Webhook.validate()...)
	errs = append(errs, c.RemoteConnector.Validate())
	errs = append(errs, c.validateChat()...)
	errs = append(errs, c.validateAlerts()...)
	s := &c.Settings
	if s.WorkerTimeoutSeconds < MinWorkerTimeoutSeconds || s.WorkerTimeoutSeconds > MaxWorkerTimeoutSeconds {
		errs = append(errs, fmt.Errorf("settings.worker_timeout_seconds: %d is out of range; must be between %d and %d", s.WorkerTimeoutSeconds, MinWorkerTimeoutSeconds, MaxWorkerTimeoutSeconds))
	}
	if s.PollIntervalMinutes < MinPollIntervalMinutes || s.PollIntervalMinutes > MaxPollIntervalMinutes {
		errs = append(errs, fmt.Errorf("settings.poll_interval_minutes: %d is out of range; must be between %d and %d",
			s.PollIntervalMinutes, MinPollIntervalMinutes, MaxPollIntervalMinutes))
	}
	if s.WebhookSweepMinutes < MinPollIntervalMinutes || s.WebhookSweepMinutes > MaxWebhookSweepMinutes {
		errs = append(errs, fmt.Errorf("settings.webhook_sweep_minutes: %d is out of range; must be between %d and %d",
			s.WebhookSweepMinutes, MinPollIntervalMinutes, MaxWebhookSweepMinutes))
	}
	if s.WebhookHealthyMinutes < 1 || s.WebhookHealthyMinutes > MaxWebhookHealthyMinutes {
		errs = append(errs, fmt.Errorf("settings.webhook_healthy_minutes: %d is out of range; must be between 1 and %d",
			s.WebhookHealthyMinutes, MaxWebhookHealthyMinutes))
	}
	if s.MaxConcurrentRuns < MinMaxConcurrentRuns || s.MaxConcurrentRuns > MaxMaxConcurrentRuns {
		errs = append(errs, fmt.Errorf("settings.max_concurrent_runs: %d is out of range; must be between %d and %d",
			s.MaxConcurrentRuns, MinMaxConcurrentRuns, MaxMaxConcurrentRuns))
	}
	if s.WorktreeRetainDays < MinWorktreeRetainDays || s.WorktreeRetainDays > MaxWorktreeRetainDays {
		errs = append(errs, fmt.Errorf("settings.worktree_retain_days: %d is out of range; must be between %d and %d",
			s.WorktreeRetainDays, MinWorktreeRetainDays, MaxWorktreeRetainDays))
	}
	if s.MinFreeDiskGB < MinMinFreeDiskGB || s.MinFreeDiskGB > MaxMinFreeDiskGB {
		errs = append(errs, fmt.Errorf("settings.min_free_disk_gb: %d is out of range; must be between %d and %d",
			s.MinFreeDiskGB, MinMinFreeDiskGB, MaxMinFreeDiskGB))
	}
	if s.DeployBackupKeep < MinDeployBackupKeep || s.DeployBackupKeep > MaxDeployBackupKeep {
		errs = append(errs, fmt.Errorf("settings.deploy_backup_keep: %d is out of range; must be between %d and %d",
			s.DeployBackupKeep, MinDeployBackupKeep, MaxDeployBackupKeep))
	}
	if s.LogRetainDays < MinLogRetainDays || s.LogRetainDays > MaxLogRetainDays {
		errs = append(errs, fmt.Errorf("settings.log_retain_days: %d is out of range; must be between %d and %d",
			s.LogRetainDays, MinLogRetainDays, MaxLogRetainDays))
	}
	if s.ArchiveRetainDays < MinArchiveRetainDays || s.ArchiveRetainDays > MaxArchiveRetainDays {
		errs = append(errs, fmt.Errorf("settings.archive_retain_days: %d is out of range; must be between %d and %d",
			s.ArchiveRetainDays, MinArchiveRetainDays, MaxArchiveRetainDays))
	}
	if s.PayloadRetainDays < MinPayloadRetainDays || s.PayloadRetainDays > MaxPayloadRetainDays {
		errs = append(errs, fmt.Errorf("settings.payload_retain_days: %d is out of range; must be between %d and %d",
			s.PayloadRetainDays, MinPayloadRetainDays, MaxPayloadRetainDays))
	}
	if s.AttachmentMaxImageBytes < MinAttachmentBytes || s.AttachmentMaxImageBytes > MaxAttachmentBytes {
		errs = append(errs, fmt.Errorf("settings.attachment_max_image_bytes: %d is out of range; must be between %d and %d",
			s.AttachmentMaxImageBytes, MinAttachmentBytes, MaxAttachmentBytes))
	}
	if s.AttachmentMaxDocumentBytes < MinAttachmentBytes || s.AttachmentMaxDocumentBytes > MaxAttachmentBytes {
		errs = append(errs, fmt.Errorf("settings.attachment_max_document_bytes: %d is out of range; must be between %d and %d",
			s.AttachmentMaxDocumentBytes, MinAttachmentBytes, MaxAttachmentBytes))
	}
	if s.AttachmentMaxTotalBytes < MinAttachmentBytes || s.AttachmentMaxTotalBytes > MaxAttachmentBytes {
		errs = append(errs, fmt.Errorf("settings.attachment_max_total_bytes: %d is out of range; must be between %d and %d",
			s.AttachmentMaxTotalBytes, MinAttachmentBytes, MaxAttachmentBytes))
	}
	if s.AttachmentMaxCount < MinAttachmentMaxCount || s.AttachmentMaxCount > MaxAttachmentMaxCount {
		errs = append(errs, fmt.Errorf("settings.attachment_max_count: %d is out of range; must be between %d and %d",
			s.AttachmentMaxCount, MinAttachmentMaxCount, MaxAttachmentMaxCount))
	}
	if s.AutoSyncMaxBehind < MinAutoSyncMaxBehind {
		errs = append(errs, fmt.Errorf("settings.auto_sync_max_behind: %d must not be negative; 0 means no cap and is never applied automatically for a negative value",
			s.AutoSyncMaxBehind))
	}
	if s.ConflictProposalTTLHours < MinConflictProposalTTLHours || s.ConflictProposalTTLHours > MaxConflictProposalTTLHours {
		errs = append(errs, fmt.Errorf("settings.conflict_proposal_ttl_hours: %d is out of range; must be between %d and %d",
			s.ConflictProposalTTLHours, MinConflictProposalTTLHours, MaxConflictProposalTTLHours))
	}
	if s.ConflictContentMaxBytes < MinConflictContentMaxBytes || s.ConflictContentMaxBytes > MaxConflictContentMaxBytes {
		errs = append(errs, fmt.Errorf("settings.conflict_content_max_bytes: %d is out of range; must be between %d and %d",
			s.ConflictContentMaxBytes, MinConflictContentMaxBytes, MaxConflictContentMaxBytes))
	}
	if s.FeaturePrefix == "" {
		errs = append(errs, errors.New("settings.feature_prefix: must not be empty; it is the first segment of every task branch"))
	} else if !refComponentRE.MatchString(s.FeaturePrefix) || strings.Contains(s.FeaturePrefix, "..") {
		errs = append(errs, fmt.Errorf("settings.feature_prefix: %q is not a usable branch prefix; use letters, digits, dot, dash or underscore and no slash", s.FeaturePrefix))
	}
	if s.DefaultBaseBranch != "" &&
		(!branchNameRE.MatchString(s.DefaultBaseBranch) || strings.Contains(s.DefaultBaseBranch, "..")) {
		errs = append(errs, fmt.Errorf("settings.default_base_branch: %q is not a valid branch name", s.DefaultBaseBranch))
	}
	if s.GoBuildCachePath != "" && !filepath.IsAbs(s.GoBuildCachePath) {
		errs = append(errs, fmt.Errorf("settings.go_build_cache_path: %q must be an absolute path", s.GoBuildCachePath))
	}
	if s.WorktreeRoot != "" && !filepath.IsAbs(s.WorktreeRoot) {
		errs = append(errs, fmt.Errorf("settings.worktree_root: %q must be an absolute path; a relative one would depend on the daemon's working directory", s.WorktreeRoot))
	}
	if err := validateLogLevel(s.LogLevel); err != nil {
		errs = append(errs, err)
	}
	if !s.ThinkingLogs.Valid() {
		errs = append(errs, fmt.Errorf("settings.thinking_logs: %q is not supported; use none, summarized or full", s.ThinkingLogs))
	}

	errs = append(errs, validateGitHub(&c.Providers.GitHub)...)
	errs = append(errs, validateTiers(c)...)
	errs = append(errs, validateAgents(&c.Agents)...)
	bugAgentConfigured := c.BugAgent == "" || (c.BugAgent == KindClaude && c.Agents.Claude != nil) || (c.BugAgent == KindCodex && c.Agents.Codex != nil)
	if !bugAgentConfigured {
		errs = append(errs, fmt.Errorf("bug_agent: %q must name an existing configured agent under agents", c.BugAgent))
	}
	errs = append(errs, validatePermissionProfiles(c)...)
	errs = append(errs, validateBugIsolation(c.BugChecks)...)
	errs = append(errs, scanSecrets(c)...)

	return errors.Join(errs...)
}

// validateTiers checks the tier vocabulary and the tier→model table (US-6).
//
// claude.model_tier, when set, must be one of the three tiers (AC-6.1) and
// must actually resolve against tiers.model_by_tier.claude — a tier nothing
// maps to is a startup error here rather than a surprise the first time the
// selected [agent.Runner] implementation tries to resolve it. Every tier key
// and every model string inside tiers.model_by_tier is checked the same way
// [validateModel] checks claude.model (AC-6.4), because a value that has
// only been relabelled must still be a legal --model argument.
func validateTiers(c *Config) []error {
	var errs []error
	configured := map[Kind]Tier{}
	if c.Agents.Claude != nil {
		configured[KindClaude] = c.Agents.Claude.ModelTier
	}
	if c.Agents.Codex != nil {
		configured[KindCodex] = c.Agents.Codex.ModelTier
	}
	for _, kind := range []Kind{KindClaude, KindCodex} {
		tier, present := configured[kind]
		if !present {
			continue
		}
		key := fmt.Sprintf("agents.%s.model_tier", kind)
		if !tier.Valid() {
			errs = append(errs, &UnknownTierError{Key: key, Value: string(tier)})
		} else if model, ok := c.Tiers.ResolveModel(kind, tier); !ok || strings.TrimSpace(model) == "" {
			errs = append(errs, fmt.Errorf("%s: %q requires a non-empty model at tiers.model_by_tier.%s.%s", key, tier, kind, tier))
		}
	}

	for _, kind := range sortedKinds(c.Tiers.ModelByTier) {
		if kind != KindClaude && kind != KindCodex {
			errs = append(errs, fmt.Errorf("tiers.model_by_tier.%s: unsupported coding agent; supported agents are claude and codex", kind))
		}
		byTier := c.Tiers.ModelByTier[kind]
		for _, tier := range sortedTiers(byTier) {
			model := byTier[tier]
			if !tier.Valid() {
				errs = append(errs, &UnknownTierError{Key: fmt.Sprintf("tiers.model_by_tier[%s]", kind), Value: string(tier)})
				continue
			}
			key := fmt.Sprintf("tiers.model_by_tier[%s][%s]", kind, tier)
			entry := strings.TrimSpace(model)
			switch {
			case entry == "":
				errs = append(errs, fmt.Errorf("%s: must not be empty", key))
			case !modelNameRE.MatchString(entry):
				errs = append(errs, fmt.Errorf("%s: %q is not a model name; --model takes an alias such as %q or a full model ID such as \"claude-opus-5\"", key, model, DefaultClaudeModel))
			}
		}
	}
	return errs
}

func validateLogLevel(level string) error {
	if level == "" {
		return errors.New(`settings.log_level: must not be empty; use debug, info, warn or error`)
	}
	var parsed slog.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return fmt.Errorf("settings.log_level: %q is not a level; use debug, info, warn or error", level)
	}
	return nil
}

func validateGitHub(g *GitHub) []error {
	var errs []error

	switch parsed, err := url.Parse(g.APIBase); {
	case g.APIBase == "":
		errs = append(errs, errors.New("providers.github.api_base: must not be empty"))
	case err != nil:
		errs = append(errs, fmt.Errorf("providers.github.api_base: %q is not a URL: %w", g.APIBase, err))
	case parsed.Scheme != "https" && parsed.Scheme != "http":
		errs = append(errs, fmt.Errorf("providers.github.api_base: %q must use http or https", g.APIBase))
	case parsed.Host == "":
		errs = append(errs, fmt.Errorf("providers.github.api_base: %q has no host", g.APIBase))
	case parsed.RawQuery != "" || parsed.Fragment != "":
		errs = append(errs, fmt.Errorf("providers.github.api_base: %q must be a bare base URL, with no query or fragment", g.APIBase))
	}

	// Exactly one credential source, or none at all — `init` treats a missing
	// bot credential as a warning (AC-0.5), so zero is valid here and the
	// daemon is what refuses to start without one.
	keychain := g.TokenKeychain.Service != "" || g.TokenKeychain.Account != ""
	env := g.TokenEnv != ""
	switch {
	case keychain && env:
		errs = append(errs, errors.New("providers.github.token_keychain and providers.github.token_env are both set; configure exactly one bot token source"))
	case keychain && g.TokenKeychain.Service == "":
		errs = append(errs, errors.New("providers.github.token_keychain.service: required when providers.github.token_keychain.account is set"))
	case keychain && g.TokenKeychain.Account == "":
		errs = append(errs, errors.New("providers.github.token_keychain.account: required when providers.github.token_keychain.service is set"))
	}
	if env && !envVarNameRE.MatchString(g.TokenEnv) {
		errs = append(errs, fmt.Errorf("providers.github.token_env: %q is not an environment variable name; this key holds the *name* of the variable that carries the token, never the token itself", g.TokenEnv))
	}
	return errs
}

func validateClaude(c *Claude) []error {
	var errs []error

	switch {
	case c.Binary == "":
		errs = append(errs, errors.New("claude.binary: must not be empty"))
	case strings.ContainsRune(c.Binary, filepath.Separator) && !filepath.IsAbs(c.Binary):
		errs = append(errs, fmt.Errorf("claude.binary: %q must be an absolute path or a bare command name", c.Binary))
	}
	if c.SettingsPath != "" && !filepath.IsAbs(c.SettingsPath) {
		errs = append(errs, fmt.Errorf("claude.settings_path: %q must be an absolute path", c.SettingsPath))
	}
	if c.TimeoutSeconds < MinClaudeTimeoutSeconds || c.TimeoutSeconds > MaxClaudeTimeoutSeconds {
		errs = append(errs, fmt.Errorf("claude.timeout_seconds: %d is out of range; must be between %d and %d",
			c.TimeoutSeconds, MinClaudeTimeoutSeconds, MaxClaudeTimeoutSeconds))
	}
	errs = append(errs, validateAutoCompact(c)...)
	errs = append(errs, validateNoForbiddenFlag(c)...)
	return errs
}

// validateAgents checks the agents: namespace (T-7.1). Only Codex has
// anything to check today: Claude's configuration still lives at the
// deprecated top-level claude: key, and agents.claude: is validated for
// nothing beyond the presence conflict [Decode] already refuses eagerly
// (AC-7.9) — this package does not read its contents.
func validateAgents(a *Agents) []error {
	if a.Claude == nil && a.Codex == nil {
		return []error{errors.New("agents: at least one supported coding agent is required (claude or codex)")}
	}
	var errs []error
	if a.Claude != nil {
		errs = append(errs, prefixAgentValidation("agents.claude", validateClaude(a.Claude))...)
	}
	if a.Codex != nil {
		errs = append(errs, validateCodex(a.Codex)...)
	}
	return errs
}

func prefixAgentValidation(path string, input []error) []error {
	out := make([]error, 0, len(input))
	for _, err := range input {
		message := err.Error()
		message = strings.ReplaceAll(message, "claude.", path+".")
		out = append(out, errors.New(message))
	}
	return out
}

// validateCodex checks agents.codex, present only when the operator
// configured it at all — there is no default Codex configuration the way
// [Claude] has one, so every field here is required rather than defaulted
// (AC-7.8).
func validateCodex(c *Codex) []error {
	var errs []error

	switch {
	case c.Binary == "":
		errs = append(errs, errors.New("agents.codex.binary: must not be empty"))
	case strings.ContainsRune(c.Binary, filepath.Separator) && !filepath.IsAbs(c.Binary):
		errs = append(errs, fmt.Errorf("agents.codex.binary: %q must be an absolute path or a bare command name", c.Binary))
	}

	// Matches claude.timeout_seconds's own bounds (T-7.1): the wall-clock
	// kill is the same kind of value for either tool, and there is no
	// measurement suggesting Codex needs a different window.
	if c.TimeoutSeconds < MinClaudeTimeoutSeconds || c.TimeoutSeconds > MaxClaudeTimeoutSeconds {
		errs = append(errs, fmt.Errorf("agents.codex.timeout_seconds: %d is out of range; must be between %d and %d",
			c.TimeoutSeconds, MinClaudeTimeoutSeconds, MaxClaudeTimeoutSeconds))
	}

	// Absolute only, and checked here rather than at launch: each of these
	// becomes a --add-dir widening the child's sandbox, and a relative path
	// would be resolved against the worktree, quietly granting something
	// other than what the operator wrote.
	for i, root := range c.WritableRoots {
		switch {
		case strings.TrimSpace(root) == "":
			errs = append(errs, fmt.Errorf("agents.codex.writable_roots[%d]: must not be empty", i))
		case !filepath.IsAbs(root):
			errs = append(errs, fmt.Errorf("agents.codex.writable_roots[%d]: %q must be an absolute path", i, root))
		}
	}

	return errs
}

// normalize trims the incidental differences — surrounding whitespace, a
// trailing slash on the API base — that would otherwise turn into confusing
// validation failures or duplicated URLs.
func (c *Config) normalize() {
	c.Settings.DefaultBaseBranch = strings.TrimSpace(c.Settings.DefaultBaseBranch)
	c.Settings.FeaturePrefix = strings.TrimSpace(c.Settings.FeaturePrefix)
	c.Settings.WorktreeRoot = strings.TrimSpace(c.Settings.WorktreeRoot)
	c.Settings.GoBuildCachePath = strings.TrimSpace(c.Settings.GoBuildCachePath)
	c.Settings.LogLevel = strings.ToLower(strings.TrimSpace(c.Settings.LogLevel))
	c.Settings.ThinkingLogs = ThinkingLogs(strings.ToLower(strings.TrimSpace(string(c.Settings.ThinkingLogs))))

	c.Providers.GitHub.APIBase = strings.TrimRight(strings.TrimSpace(c.Providers.GitHub.APIBase), "/")
	c.Providers.GitHub.TokenEnv = strings.TrimSpace(c.Providers.GitHub.TokenEnv)
	c.Providers.GitHub.TokenKeychain.Service = strings.TrimSpace(c.Providers.GitHub.TokenKeychain.Service)
	c.Providers.GitHub.TokenKeychain.Account = strings.TrimSpace(c.Providers.GitHub.TokenKeychain.Account)

	if c.Agents.Claude != nil {
		c.Agents.Claude.Binary = strings.TrimSpace(c.Agents.Claude.Binary)
		c.Agents.Claude.SettingsPath = strings.TrimSpace(c.Agents.Claude.SettingsPath)
		c.Agents.Claude.ModelTier = Tier(strings.TrimSpace(string(c.Agents.Claude.ModelTier)))
	}
	for name, profile := range c.ToolProfiles.Permissions {
		profile.Sandbox = strings.TrimSpace(profile.Sandbox)
		if profile.Codex != nil {
			profile.Codex.Sandbox = strings.TrimSpace(profile.Codex.Sandbox)
		}
		c.ToolProfiles.Permissions[name] = profile
	}
	// A ModelByTier inner map is copied by the outer range, but its value
	// header still points at the same backing map, so trimming in place
	// lands on the configuration validation and the harness will both read.
	for _, byTier := range c.Tiers.ModelByTier {
		for tier, model := range byTier {
			byTier[tier] = strings.TrimSpace(model)
		}
	}
	if c.Agents.Codex != nil {
		c.Agents.Codex.Binary = strings.TrimSpace(c.Agents.Codex.Binary)
		c.Agents.Codex.ModelTier = Tier(strings.TrimSpace(string(c.Agents.Codex.ModelTier)))
	}
}
