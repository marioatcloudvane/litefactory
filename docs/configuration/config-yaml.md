# config.yaml reference

[Documentation home](../README.md) · [Configuration](README.md) · [Coding agents](coding-agents.md) · [Permissions](permissions.md)

This page lists every key litefactory reads from `config.yaml`. The file lives at `$LF_HOME/config.yaml` (by default `~/.litefactory/config.yaml`). `litefactory init` creates it and never overwrites an existing one.

## How the file is read

- **Live reload for a few keys; restart for the rest.** The running daemon re-reads the file on `SIGHUP` (`kill -HUP <pid>`) and on the heartbeat after the file changed (within about 30 seconds). It applies only `tiers`, `agents.<agent>.model_tier`, `settings.poll_interval_minutes`, `settings.webhook_sweep_minutes` and `settings.webhook_healthy_minutes`; a run already launched keeps its model. Any other changed key is logged as `config change needs a restart` with the key names and stays as it was started; stop and start the daemon for those (see [running the daemon](../operations/running-the-daemon.md)). A file that does not load is logged as `config reload rejected` and the running configuration stays. Selected graph deny groups are resolved from the current file at admission and once per new or resumed agent attempt. Other commands (`repo add`, `doctor`, and so on) read the file each time you run them.
- **Unknown keys are refused.** A misspelled or removed key stops the load with a message that names it. A file with more than one YAML document is refused too.
- **Missing keys are fine.** Each key has a default. A key you write is checked, so a written `0` is not replaced by the default; it is either accepted or refused by the range check.
- **All problems are reported at once.** A bad file lists every failure, so you can fix them in one pass.
- **No secrets in the file.** Every string value is scanned for credential shapes. A literal token anywhere stops the load. Use a Keychain reference or the name of an environment variable instead.
- **Booleans are strict** for `validate.auto_start`, `settings.mcp_auto_start` and `settings.allow_mcp_story_creation`. Write plain `true` or `false`; quoted strings, null and `yes`/`no` are refused.
- **Empty file.** An empty file loads as all defaults, but it is not runnable: you still need at least one agent and the four required permission profiles.

Types below: string, integer, boolean, list, mapping. "Range" is the allowed values; outside it, the load fails (nothing is silently clamped).

## Worked example

`litefactory init` writes the file below (shortened here; the real file also lists the full tool lists and every permission profile). The numbers are the defaults in this version.

```yaml
validate:
  auto_start: false

webhook:
  listen: "127.0.0.1:8787"
  public_url: ""

settings:
  worker_timeout_seconds: 1800
  team_source: ""
  poll_interval_minutes: 60
  webhook_sweep_minutes: 180
  webhook_healthy_minutes: 360
  max_concurrent_runs: 3
  default_base_branch: ""
  feature_prefix: "lf"
  worktree_root: ""
  worktree_retain_days: 14
  min_free_disk_gb: 2
  go_build_cache_path: ""
  log_level: "info"
  auto_sync_base: true
  auto_sync_max_behind: 100
  block_run_on_conflict: true

providers:
  github:
    api_base: "https://api.github.com"
    token_keychain:
      service: "litefactory"
      account: "github-bot"

agents:            # first entry is the default agent
  claude:
    binary: "claude"
    model_tier: "balanced"
  codex:
    binary: "codex"
    model_tier: "balanced"

tiers:
  model_by_tier:
    claude: {balanced: "sonnet", fast: "haiku", flagship: "opus"}
    codex: {balanced: "gpt-6-astra", fast: "gpt-5.6-luna", flagship: "gpt-6-astra"}

tool_profiles:
  permissions:
    implement:
      attachments: false
      claude: {tools: [...], allowed_tools: [...]}
      codex: {sandbox: "workspace-write"}
    # research, plan, validate, spike-investigator, spike-fixer follow
```

Nested keys below are written with dots, for example `settings.log_level` means `log_level` under `settings:`.

## validate

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `validate.auto_start` | boolean | `false` | `true` or `false` | When true, the daemon starts Validate by itself once Implement has finished every approved story of a parent issue. When false, the owner starts it with `/validate`. See [owner commands](../guides/owner-commands.md). |

## webhook

For setup, security and troubleshooting, see [GitHub setup](../getting-started/github-setup.md) and the [webhook guide](../getting-started/github-setup.md).

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `webhook.listen` | string | `127.0.0.1:8787` | `host:port`, host not empty, port 1 to 65535; or empty | Address the local webhook listener binds. Empty turns the listener off. The default is loopback only; to accept outside traffic you must write another address. |
| `webhook.public_url` | string | empty | absolute `http` or `https` URL with a host; or empty | Address GitHub sends webhooks to. When set, `repo add` and `repo webhook` register the webhook. Empty means no registration and polling only. An `http` URL sends payloads unencrypted. |

## chat

Optional read-only Discord chat. Leave the whole `chat` mapping out to turn it off. For the full setup and use, see [Discord](../discord.md).

If the `chat.discord` mapping is present, all of its keys are checked, even with `enabled: false`.

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `chat.discord.enabled` | boolean | `false` | `true` or `false` | Turns the Discord adapter on. When true, `webhook.listen` must be non-empty and `webhook.public_url` must be an `https` URL with a host and no user info. |
| `chat.discord.application_id` | string | none (required) | numeric ID, no leading zero, up to 20 digits | The Discord application. |
| `chat.discord.public_key` | string | none (required) | 64 hex characters (a 32-byte Ed25519 key) | Key Discord signs requests with, from the developer portal. |
| `chat.discord.token_keychain.service` | string | empty | non-empty when `account` is set | Keychain service holding the bot token. Needs `account`. |
| `chat.discord.token_keychain.account` | string | empty | non-empty when `service` is set | Keychain account for the bot token. |
| `chat.discord.token_env` | string | empty | environment variable name `[A-Za-z_][A-Za-z0-9_]*` | Name (not value) of an environment variable holding the bot token. Give exactly one of `token_keychain` or `token_env`. |
| `chat.discord.owner_id` | string | none (required) | numeric ID | The one Discord user the adapter listens to. |
| `chat.discord.channel_ids` | list of strings | none (required) | at least one unique numeric ID | Channels the adapter may use. |
| `chat.discord.notice_channel_id` | string | empty | numeric ID that is also in `channel_ids`; or empty | Channel for task notices. |

## settings

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `settings.denyrules` | map | empty | case-sensitive names matching `[A-Za-z][A-Za-z0-9_-]*`, each with a nonempty `deny` string list | Reusable restrictions selected by graph or agent-node `lf_deny`. See [named deny groups](permissions.md#named-deny-groups) and the [local team example](../cli/teams.md#select-deny-groups-in-a-local-team). |
| `settings.team_source` | string | `""` | the absolute path of a `teams/source` folder, or empty | The folder `litefactory team install` builds teams from when `--source` is left out. Empty means `--source` is required. An old catalogue URL still loads, but installing from it is refused with a message naming the folder form. See [teams](../cli/teams.md). |
| `settings.worker_timeout_seconds` | integer | `1800` | 60 to 86400 | Default allowance for one worker attempt, in exact seconds. An explicit node `lf_budget` of 1–1440 whole minutes takes precedence. |
| `settings.poll_interval_minutes` | integer | `60` | 1 to 180 | How often the daemon lists GitHub when no webhook woke it sooner. Webhooks are the fast path; this is the safety net. The old `poll_interval_seconds` is refused and is not converted. |
| `settings.webhook_sweep_minutes` | integer | `180` | 1 to 1440 | Listing interval for a repository or Linear project whose webhook delivered within `webhook_healthy_minutes`. The listing is then only a safety sweep; failed GitHub deliveries are still redelivered from the delivery log every five minutes. A value not above `poll_interval_minutes` turns this off. |
| `settings.webhook_healthy_minutes` | integer | `360` | 1 to 10080 | How recent a webhook delivery must be for `webhook_sweep_minutes` to apply. Without one (no webhook, a broken one, a quiet repository, or right after a restart) the repository keeps `poll_interval_minutes`. |
| `settings.max_concurrent_runs` | integer | `3` | 1 to 16 | Shared execution capacity in slots. Each step reserves its DOT cost; omitted costs are 1. See [slot costs](../guides/workflow.md#execution-capacity). |
| `settings.default_base_branch` | string | empty | branch name: starts with a letter or digit, then letters, digits, `.`, `_`, `-`, `/`; no `..`; or empty | Base branch for new repository registrations. Empty finds it from the remote. `repo add --base` wins. Stored registrations do not change. |
| `settings.feature_prefix` | string | `lf` | not empty; letters, digits, `.`, `_`, `-`; starts with a letter or digit; no `/` or `..` | First segment of every task branch. `repo add --prefix` wins. |
| `settings.worktree_root` | string | empty | absolute path, or empty | Folder for task worktrees. Empty uses a per-repository sibling folder. `repo add --worktrees` wins. Stored registrations do not change. |
| `settings.worktree_retain_days` | integer | `14` | 1 to 3650 | Daily cleanup removes a safe, closed task's worktree this many days after its last completed run. See [cleanup](../operations/cleanup.md). |
| `settings.deploy_backup_keep` | integer | `5` | 1 to 100 | Newest pre-deploy database backups the daily cleanup keeps. |
| `settings.log_retain_days` | integer | `30` | 1 to 3650 | Days rotated global log files are kept before daily deletion. |
| `settings.archive_retain_days` | integer | `30` | 1 to 3650 | Days archive files and the run logs they cover are kept before daily deletion. |
| `settings.payload_retain_days` | integer | `30` | 1 to 3650 | Days after a closed, retired task's last run before the daily pass thins its judge evidence and Validate waiver evidence copies to small summaries (the rows stay). |
| `settings.min_free_disk_gb` | integer | `2` | 0 to 10000 | Runs and check commands wait while free disk is below this many GiB (1 GiB = 2³⁰ bytes). Equality permits work; `0` turns the guard off. |
| `settings.go_build_cache_path` | string | empty | absolute dedicated directory, or empty | Main Go build cache. Empty uses `<canonical LF_HOME>-go-cache/go-build`; reviewers keep the existing `<LF_HOME>-review-cache/go-build`. |
| `settings.log_level` | string | `info` | `debug`, `info`, `warn`, `error` (case does not matter) | Log detail. `--level` on `daemon run` or `daemon start` overrides it for that run. |
| `settings.attachment_max_image_bytes` | integer | `5242880` (5 MiB) | 1024 to 209715200 | Largest single image. |
| `settings.attachment_max_document_bytes` | integer | `10485760` (10 MiB) | 1024 to 209715200 | Largest single document. |
| `settings.attachment_max_total_bytes` | integer | `26214400` (25 MiB) | 1024 to 209715200 | Largest total size of attachments in one turn. |
| `settings.attachment_max_count` | integer | `10` | 1 to 100 | Most attachments in one turn. Ingestion also needs `attachments: true` on the mode's profile. See [attachments](../guides/attachments.md). |
| `settings.auto_resume_on_session_limit` | boolean | `false` | `true` or `false` | Opt in to bounded automatic recovery after a verified provider quota limit. Setting it to `false` cancels pending automatic recoveries for good. See [recovery](../operations/recovery.md). |
| `settings.mcp_auto_start` | boolean | `true` | `true` or `false` (strict) | Prepare the factory MCP registration for each run. See [MCP](../guides/mcp.md). |
| `settings.allow_mcp_story_creation` | boolean | `false` | `true` or `false` (strict) | Allows the story-creation capability. Each creation still needs an exact, short-lived owner approval. |
| `settings.auto_sync_base` | boolean | `true` | `true` or `false` | Bring a task branch up to date with its base branch before a run. See [sync and conflicts](../guides/sync-and-conflicts.md). |
| `settings.auto_sync_max_behind` | integer | `100` | 0 or more (no upper limit) | Limits automatic merges in task/base preparation. Beyond the cap, synchronization is skipped and the original request continues with a caveat. `0` means unlimited. Negative values are refused. |
| `settings.block_run_on_conflict` | boolean | `true` | `true` or `false` | Deprecated compatibility setting. Both values allow the original request to continue through preparation conflicts with preserved edits and a caveat. Final save and integration checks still apply. |
| `settings.suggest_conflict_resolution` | boolean | `false` | `true` or `false` | After a blocked conflict, ask a model (with no tools) to suggest a fix and post it. This sends repository file content to a model. Applying a suggestion needs separate approval. |
| `settings.conflict_proposal_ttl_hours` | integer | `24` | 1 to 720 | Hours a conflict suggestion stays pending before it expires. |
| `settings.conflict_content_max_bytes` | integer | `16384` (16 KiB) | 256 to 1048576 | Total conflicting file content sent to the model in one blocked merge. |
| `settings.thinking_logs` | string | `none` | `none`, `summarized`, `full` | Whether factory agent runs (workflow nodes, judge, doctor, repair, log analyst, drift analyst, standards author and chat) log the model's thinking. Providers expose summaries of their thinking, not the raw chain of thought; `full` means the most detailed summary each provider offers. Codex gets `model_reasoning_summary` `concise` (summarized) or `detailed` (full); Claude gets `--thinking-display summarized` for both, and a Claude binary that does not accept that flag runs without it after one warning. The Discord conversation is never affected. Summaries appear as `reasoning` entries in the run digest. Read at daemon start. |

Refused old root keys: `max_concurrent_runs`, `default_base_branch`, `feature_prefix`, `worktree_root`, `worktree_retain_days`, `log_level` (move them under `settings`), `poll_interval_seconds`, `github` (now `providers.github`), `claude` (now `agents.claude`), `default_agent` (the first entry under `agents` is the default), `teams` and `settings.team_config` (delete them; agents are built in).

Selected groups use the same catalogue and additive graph selection for both runtimes. Codex 0.160.0 admits only plain literal `Bash(...:*)` prefixes and bare `Agent`; `Read`, `Edit`, named agents and unsupported command forms refuse the whole launch. Its protected configuration preserves the existing file login and canonical session/usage store. See [Codex support and session compatibility](permissions.md#codex-support-and-session-compatibility) for version, authentication, native matching and refusal limits.

## providers.github

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `providers.github.api_base` | string | `https://api.github.com` | `http` or `https` URL with a host, no query or fragment; trailing `/` is removed | GitHub REST API root. Change it for GitHub Enterprise. |
| `providers.github.token_keychain.service` | string | empty (init writes `litefactory`) | not empty when `account` is set | Keychain service of the bot token. |
| `providers.github.token_keychain.account` | string | empty (init writes `github-bot`) | not empty when `service` is set | Keychain account of the bot token. |
| `providers.github.token_env` | string | empty | environment variable name `[A-Za-z_][A-Za-z0-9_]*` | Name (not value) of an environment variable holding the bot token. Meant for a foreground `daemon run`. With `daemon start`, the value is copied into the private LaunchAgent plist, so prefer the Keychain. |

Set at most one of `token_keychain` and `token_env`. Setting neither passes the file check, but the daemon will not start without a bot token. See [GitHub setup](../getting-started/github-setup.md).

## bug_agent

`bug_agent` is an optional top-level preference naming a configured agent (`claude` or `codex`). An unknown name or an agent absent from `agents` is a configuration error. It does not install an agent, change its grants or change Story selection.

```yaml
bug_agent: codex
agents:
  claude: {} # retains the general default
  codex: {}
```

Bug selection at dispatch and continuation is: explicit `Coding Agent:` label on the Bug → immediate parent's recorded agent, otherwise its single valid agent label → `bug_agent` → first configured agent. Ambiguous and unknown labels are refused. No agent label is written to an unlabelled Bug. Hand-filed Bugs, log-analysis and Validate follow-ups, and babysitter-origin Bugs use this same rule; source links in their text do not establish parentage.

**Inheritance exception:** a Claude parent overrides `bug_agent: codex`. Parent inheritance can therefore change an existing installation's Bug selection even when its configuration has not changed. To override that parent for one Bug, use an explicit Codex label on the Bug.

Only the direct provider relationship is read, within the configured credential's visibility. The latest persisted parent run (including a failed run) wins over its current label. No further ancestors are consulted and no parent session is created. Ticket providers without parent relationships, such as Linear, skip the parent step and continue with `bug_agent` or the first configured agent. A successful nullable parent read can establish no observable parent; lookup failures remain errors or deferred retries, rather than silently choosing the setting. Reads of parent labels and local run history are separate observations, not an atomic snapshot.

An executing invocation keeps its recorded agent. Later continuations reapply selection, and a provider change uses the existing cold-start/recovery controls rather than resuming another provider's conversation. Missing role grants remain a refusal, without automatic provider failover. [Bug workflow](../workflow/bug-runtime.md) and [judge precedence](../guides/judge.md) describe the unchanged gates and independent advisory selection.

## agents

`agents` is an ordered mapping. Only `claude` and `codex` are allowed, and at least one must be present. Nothing is configured implicitly. The first entry is the general default; reorder to change it. Bugs first apply their explicit label, direct parent and optional `bug_agent` preference as described above. If you write an agent's mapping, its omitted keys take the defaults below. `agents.<name>.model` is refused; pick a tier and set the model under `tiers`. See [coding agents](coding-agents.md).

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `agents.claude.binary` | string | `claude` | bare command name or absolute path (a relative path with `/` is refused) | Claude Code executable. Use an absolute path for the launchd agent. |
| `agents.claude.model_tier` | string | `balanced` | `flagship`, `balanced`, `fast`; must have a model in `tiers` | Capability tier of the model. |
| `agents.claude.autocompact` | string | `100k` | `auto`, `100k` to `999k`, `1000k` or `1M`; not empty | Context size at which Claude compacts the conversation. |
| `agents.claude.tools` | list of strings | `Read, Glob, Grep, Edit, Write, Bash, Task` | at least one bare tool name | The real tool boundary (`--tools`). |
| `agents.claude.allowed_tools` | list of strings | the init list (read-only git rules, `go build/test/vet`, `gofmt`, `grep`, `sed -n`, `head`, `tail`, `wc`, `mkdir`, plus `Read`, `Glob`, `Grep`, `Edit`, `Write`) | `Tool` or `Tool(qualifier)`; bare `Bash` and `Bash(*)` are refused | Extra approvals (`--allowedTools`). Defence in depth, not the boundary. |
| `agents.claude.tool_ceiling` | list of strings | same as `tools` when left out | must contain every tool in `tools` and in every profile | Upper bound on any tool list. `init` writes `tools` plus `WebSearch` and `WebFetch`, so Research can use the web. |
| `agents.claude.settings_path` | string | `$LF_HOME/claude-settings.json` | absolute path, or empty | Factory-controlled Claude settings file. |
| `agents.claude.timeout_seconds` | integer | `1800` | 60 to 86400 | Deprecated migration input for the single worker default; see worker timing below. |
| `agents.claude.forward_anthropic_env` | boolean | `false` | `true` or `false` | Forward `ANTHROPIC_*` variables to Claude. A wrong key can break Keychain sign-in; leave it off unless you need it. |
| `agents.codex.binary` | string | `codex` | as for Claude | Codex executable. |
| `agents.codex.model_tier` | string | `balanced` | `flagship`, `balanced`, `fast` | Capability tier of the model. |
| `agents.codex.timeout_seconds` | integer | `1800` | 60 to 86400 | Deprecated migration input for the single worker default; see worker timing below. |
| `agents.codex.writable_roots` | list of strings | empty | absolute paths, none empty | Extra folders Codex may write besides the worktree (for example a build cache). Each one widens the sandbox. |
| `agents.codex.network_access` | boolean | `false` | `true` or `false` | Allow network in the workspace-write sandbox. This also allows outbound traffic, not just local test servers. |
| `agents.codex.allow_user_config` | boolean | `false` | `true` or `false` | Let ordinary Codex runs read your personal Codex config. Selected deny-group runs always use protected factory configuration and exclude personal/project policy layers. |

## tiers

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `tiers.model_by_tier.claude.flagship` | string | `opus` | model name: starts with a letter, then letters, digits, `.`, `_`, `-` | Model for the flagship tier. |
| `tiers.model_by_tier.claude.balanced` | string | `sonnet` | same | Model for the balanced tier. |
| `tiers.model_by_tier.claude.fast` | string | `haiku` | same | Model for the fast tier. |
| `tiers.model_by_tier.codex.flagship` | string | `gpt-6-astra` | same | Model for the flagship tier. |
| `tiers.model_by_tier.codex.balanced` | string | `gpt-6-astra` | same | Model for the balanced tier. |
| `tiers.model_by_tier.codex.fast` | string | `gpt-5.6-luna` | same | Model for the fast tier. |

Only `claude` and `codex` and the three tiers are accepted names. Every agent you configure needs a non-empty model for its chosen tier. If you write an agent's mapping, write all three tiers; unmentioned agents keep their defaults. A valid name does not prove the provider offers that model.

## tool_profiles

`tool_profiles.permissions` maps a profile name to what a run in that mode may do. The generated file holds the four required profiles plus the two Spike roles. See [permissions](permissions.md) for the meaning.

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `tool_profiles.permissions.<name>` | mapping | none | `<name>` must be `research`, `plan`, `implement`, `validate` (all four required), or an optional role: `validate-repair`, `bug-fixer` (the Bug agent), `spike-investigator`, `spike-fixer` | One profile. The retired `bug-analyst` is accepted and ignored; any other name is refused. A missing optional role blocks only that role's work. |
| `...<name>.attachments` | boolean | `false` | `true` or `false`; must be `false` for the optional roles | Lets runs in this mode ingest attachments. Init sets `true` for Research and Plan. |
| `...<name>.claude.tools` | list of strings | none | non-empty; all inside `agents.claude.tool_ceiling` | Tool boundary for this profile. |
| `...<name>.claude.allowed_tools` | list of strings | empty | same rules as `agents.claude.allowed_tools`; each rule must name a tool in this profile's `tools` | Extra approvals for this profile. |
| `...<name>.codex.sandbox` | string | none | `read-only` or `workspace-write` | Filesystem boundary for Codex. |

Rules the check enforces:

- Each of the four required profiles needs a `claude` cell if Claude is configured and a `codex` cell if Codex is configured, and no cell for an agent that is not configured.
- `validate` must stay read-only: Codex sandbox `read-only`; Claude tools only `Read`, `Glob`, `Grep`, `Task` and `Bash`, where `Bash` is allowed only with the fixed read-only reviewer rules (`Bash(git diff:*)`, `git log`, `git show`, `git ls-tree`, `git grep`, `git status`, `git rev-parse`, `cat`, `head`, `ls`, `wc`, `rg`).
- Roles: `spike-investigator` is read-only (Claude `Read`, `Glob`, `Grep`; Codex `read-only`). `bug-fixer` and `validate-repair` need Codex `workspace-write`, with a Claude surface limited to `Read, Glob, Grep, Edit, MultiEdit, Write, Bash, Task, SendMessage, WebFetch, WebSearch`. `spike-fixer` needs `workspace-write` and only `Read, Glob, Grep, Edit, MultiEdit, Write`. A missing `spike-investigator` or `spike-fixer` blocks Spike.
- A profile name must be lower case: letters, digits, `_`, `-`, up to 40 characters.
- No value may contain the Claude flag that disables permission checks.

## bug_checks

Optional. This is the operator's ceiling for the sandbox that runs Bug checks. Without it, Bug checks are blocked and other work is not affected. The check commands themselves live in the repository, not here; see [Bug checks](../bug-checks.md). Per-repository stack overrides are in [stack profiles](../stack-profiles.md).

Checks run under the Codex sandbox: files are readable except `deny_read` and `$LF_HOME`, writes go only to the worktree, a private temp folder and `writable_roots`, and the network is off.

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `bug_checks.binary` | string | none (required if `bug_checks` is present) | absolute path to the Codex CLI | Executable that applies the sandbox. |
| `bug_checks.path` | string | none (required) | colon-separated list of absolute directories, none `/` | `PATH` the checks run with. It must also reach `node` if Codex is the npm launcher. |
| `bug_checks.writable_roots` | list of strings | empty | clean absolute directories other than `/`, no quotes, backslashes or control characters | Extra writable folders, for example compiler caches. |
| `bug_checks.deny_read` | list of strings | empty | clean absolute paths other than `/`, same character limits | Paths checks may not read, for example `~/.ssh` written out in full. |
| `bug_checks.environment` | list of strings | empty | distinct environment variable names | Names of your environment variables passed to checks. Never put values here. |
| `bug_checks.network` | boolean | `false` | `true` or `false` | Opens the network, loopback included, for tests that start local servers. There is no loopback-only mode. |

## `alerts`

This optional block defaults enabled and leaves existing work scheduling,
conversations and task-report recovery unchanged. An absent block remains valid.
See [factory alerts](../discord.md#factory-alerts) for a complete example, owner
commands, recovery and installed verification.

| Key | Type | Default | Range | Effect |
| --- | --- | --- | --- | --- |
| `alerts.enabled` | boolean | `true` | `true` or `false` | Controls all alert notifications; observation and retained state continue. |
| `alerts.channel_id` | string | empty | numeric member of `chat.discord.channel_ids`, or empty | Destination override; empty uses `chat.discord.notice_channel_id`. Missing or unusable delivery is reported unavailable. |
| `alerts.mention_owner` | string | `critical` | `critical`, `none` | Only critical openings/escalations may construct the configured owner mention. |
| `alerts.cooldown_minutes` | integer | `60` | 1–10080 | Recovery-to-recurrence notification cooldown; incidents remain visible. |
| `alerts.pool_wait_minutes` | integer | `30` | 1–10080 | Eligible work waiting beyond this interval with a full shared pool opens a critical incident. |
| `alerts.no_progress_minutes` | integer | `120` | 1–10080 | Task progress delay; authoritative owner and planned waits are excluded. |
| `alerts.no_progress_open_minutes` | integer | `5` | 1–10080 | How long a `no_progress` failure must persist, without an interrupting clean scan, before the incident opens; shorter flaps never page. |
| `alerts.delivery_wait_minutes` | integer | `15` | 1–10080 | Original report-delivery uncertainty delay before warning. |
| `alerts.quiet_hours.enabled` | boolean | `true` | `true` or `false` | Hold warning notifications for a digest; critical notifications bypass quiet hours. |
| `alerts.quiet_hours.start` | string | `23:00` | `HH:MM`, host-local 24-hour clock | Inclusive quiet-hours start. |
| `alerts.quiet_hours.end` | string | `07:00` | `HH:MM`, distinct from start when enabled | Quiet-hours end. |
| `alerts.rules` | mapping of booleans | all six enabled | `disk_low`, `pool_blocked`, `no_progress`, `provider_failure`, `task_stuck`, `delivery_stuck` | Each `false` suppresses that rule's openings, pending notifications and all-clears until reenabled. |

Global timed suppression and per-rule mutes are runtime controls retained in the
database. They compose with configuration disablement; no command overrides a
configured `false`. No CI or production-deploy rule is registered by this block.

## Environment variables

These are the variables litefactory reads or hands on. Values you export in a terminal do not reach a daemon started by launchd; `daemon start` records `LF_HOME` and `PATH` when you run it, so run it again after changing them.

| Variable | Read by | Effect |
| --- | --- | --- |
| `LF_HOME` | every command | Folder that holds `config.yaml`, the database, logs and worktree state. Default `~/.litefactory`. A relative value is made absolute. Use the same value for the CLI and the daemon. |
| `PATH` | daemon, git, agent runs | Used to find bare command names such as `claude`, `codex` and `git`. `daemon start` copies yours into the LaunchAgent. If it is empty, a minimal system path is used. |
| the variable named in `providers.github.token_env` | daemon | Bot token (foreground use). `daemon start` writes it into the private plist and warns you. |
| the variable named in `chat.discord.token_env` | daemon | Discord bot token. `daemon start` does not copy this one into the LaunchAgent, so under launchd use `token_keychain`. |
| names in `bug_checks.environment` | Bug checks | Passed from the daemon's environment into checks. |
| `HOME`, `USER`, `SHELL`, `LANG`, `LC_ALL`, `TERM`, `TMPDIR` | agent runs | Passed through to the coding agent. All other variables, including `GITHUB_TOKEN`, `GH_TOKEN` and anything named like a secret, are not passed. |
| `ANTHROPIC_*` | Claude runs | Passed only if `agents.claude.forward_anthropic_env` is `true`. |
| `SSH_AUTH_SOCK` | git only | Passed to the git commands the factory runs, never to the agent. |

[Documentation home](../README.md) · [Configuration](README.md) · [CLI reference](../cli/command-reference.md) · [Usage meter](../meter.md)

## Worker timing and timeout recovery

A node's explicit `lf_budget` wins; otherwise `settings.worker_timeout_seconds` supplies the allowance. The factory displays and enforces the same effective deadline, including an earlier parent deadline. Provider defaults do not shorten a node allowance. Canonical source Implement story workers declare 120 minutes; Validate repair retains its explicit 15 minutes. Installed team releases are unchanged.

If the new setting is absent, an explicitly written legacy `agents.claude.timeout_seconds` or `agents.codex.timeout_seconds` migrates exactly, including seconds that are not whole minutes. Equal explicit legacy values are unambiguous; conflicting values are a startup error identifying both keys and values. Set `settings.worker_timeout_seconds` explicitly to resolve that conflict. Explicit new configuration wins over legacy values. Legacy keys produce deprecation diagnostics and can be removed after migration; an omitted provider timeout does not count as an explicit value. With no explicit value, the default is 1800 seconds.

On timeout the factory stops the attempt and keeps available branch, worktree, session, checkpoints, logs and result receipts. A timed-out Implement story stays stopped across restart. Its story-issue notice states the effective limit and retained progress; one authorized owner reply on that issue resumes the kept work through the existing scheduler without another approval. Replaying the same reply cannot resume it again. Other workers retain their existing retry behavior, described by their timeout notice. Publication authority and recovery protections remain separate from worker timing.

Factory-only evidence collection after expiry has one independent allowance of at most 30 seconds. Missing evidence and cleanup failures are reported explicitly; remote notice delivery is separate and cannot extend that allowance.

## `remote_connector`

The remote read connector is disabled by default. `enabled`, `listen`, fixed
HTTPS `resource_url` and `issuer_url`, numeric `owner_id`, `github_client_id`,
`github_secret`, `cookie_secret` and exact `allowed_origins` configure it. Secret
references use either `keychain: {service: ..., account: ...}` or `env: NAME`;
launchd requires the keychain. The listener is numeric loopback only, default
`127.0.0.1:8788`. Enablement also requires the trusted local grant-control host
from #1187; an operator setting cannot supply readiness.

See [remote connector setup](../guides/remote-connector.md) for the complete
configuration, dedicated GitHub OAuth app, fixed HTTPS proxy/discovery/callback
routes, token policy and sibling integration contracts. Overview content and
hosted Claude/ChatGPT checks belong to #1188.

## Dedicated Go build caches and disk observations

Normal factory Go builds and isolated checks use the dedicated main cache selected
by `settings.go_build_cache_path`. The factory creates missing directories and
reuses valid populated directories without ownership claims. Root, home,
factory-home, host-cache and worktree overlaps, symlink cache components and local
main/reviewer overlap fail setup clearly; there is no host-cache fallback.
`GOCACHEPROG` external cache programs are incompatible with this on-disk routing.
Custom directories must remain dedicated: there is no cross-home exclusivity
check, ownership registry, claim or recovery workflow.

The main cache starts cold, so initial builds can take longer. Existing read-only
reviewer cache contents remain at the existing `<LF_HOME>-review-cache/go-build`
path, including when `LF_HOME` names a symlink to the factory home. Host cache data is neither
migrated nor retired; Go module-download settings and caches remain unchanged.
Only the selected cache data directory is added to each process's sandbox write
roots. Existing explicitly configured write roots remain configured.

Existing CLI health/status, messaging health/status and ask facts show the guarded
filesystem, free space, configured stop threshold, actual disk hold, both cache
paths and whether each is on the same, another or an unknown filesystem. Values
use GiB even though the compatible setting name remains `min_free_disk_gb`.
Below the threshold, new work waits; queued and active work remain preserved.
Daemon free-space probe errors log and permit dispatch, while an independent
check-launch probe error refuses that check. With the guard disabled, free-space
observations are display only and cannot hold admission.

Cache sizes are approximate logical bytes of regular files, not allocated or
reclaimable space. One background observer gives each cache a bounded slice per
round, at most once every five minutes, retaining progress across rounds. Status
shows observed partial bytes, examined entries, pass start and progress time
separately from any last complete reading and its original observation interval.
A partial reading is visible before a complete one exists; concurrent file changes
mean it is not a guaranteed lower bound on current live size. Symlinks and other
volumes are not traversed; unsupported depth and read errors remain incomplete.
Unknown, interrupted, stale and error readings are labelled rather than shown as
zero or refreshed merely because health was published again. Observation never
blocks status or admission. The slice budget stops further calls after return; it
cannot interrupt a blocked filesystem call.

`automatic_cleanup=unavailable`: this delivery does not delete caches, reclaim
space, add a manual cleanup command or supply a deletion/recovery procedure.
Native Go cache maintenance remains Go's behavior. Disk pressure still requires
operator intervention; unrelated applications can continue consuming space.
