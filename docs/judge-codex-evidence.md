# Codex advisory evidence and isolation

Judge, task advisory and brainstorm scans share a private workspace lifecycle
and the native Codex `RunJudge` transport. Each workspace contains a detached
repository checkout when available and a sibling context directory. The judge still receives
its repository path and `context/result.md` and `context/discussion.md`; task
advisory receives `context/task.json`, and brainstorm receives its captured JSON
files under `context/brainstorm`. Commits and analytical context remain pinned
at admission. Saved results, receipt recovery and availability fallback retain
their existing contracts. Claude keeps its existing transport and tool boundary.

## Workspace placement and permissions

The workspace parent is `$LF_HOME-advisory`, beside the factory home, using
resolved filesystem paths. The parent and unpredictable run directories must
be owned by the current user and have mode `0700`. Only the current run's
repository and context directories receive read grants. The parent, sibling
runs and private cleanup metadata receive no grant.

The Codex catalogue enables the native shell, removes the patch tool and optional
model tools, and retains the exact model's bundled protocol settings, context
limits and default effort. Explicit effort must appear in that client's bundled
capabilities. An unknown literal model with effort unset keeps its exact name
and uses native fallback metadata. A bounded, credential-free version check
admits the reviewed **0.160.x** client family; other versions fail visibly
without granting an availability fallback.

Shell commands run under the `factory_judge` restricted permissions profile:

- `:minimal` supplies the platform files needed to run ordinary commands.
- Canonical current-run repository and context paths are read-only.
- Shared temporary roots and their aliases, the factory home and private
  credential directories remain denied. The private Codex home, containing the
  authentication link and catalogue, stays in denied system temp.
- No filesystem location is writable. Command network access is disabled,
  approvals are `never`, web search is disabled, and optional execution,
  browser, image, agent, application and plugin surfaces remain disabled.
- The existing three scoped broker tools remain available for evidence and report
  operations. The broker provides no MCP resources.

Required read roots are compared with the same canonical deny set that is
rendered into the profile. Equal paths and containment in either direction are
rejected before model execution. Existing ancestor symlinks are resolved;
dangling or unsafe aliases fail visibly. The check uses path components, so a
sibling such as `.litefactory-advisory` is distinct from `.litefactory`.
Workspace placement also rejects private homes and shared system/runtime roots.
An unsafe custom `LF_HOME` or `TMPDIR` produces an error; there is no fallback
to temp and no broader read grant.

Repository file reads (`cat`, `rg`, `ls`) are supported. Git history access is
outside this boundary: the checkout's `.git` points into the denied clone under
factory state. Do not grant that Git directory to make history commands work.

## Cleanup and crash recovery

Normal completion and preparation failures close the private workspace. Cleanup
uses a separate bounded context even when the provider context was cancelled.
It removes the exact Git worktree registration before deleting files, restoring
owner write permission only on the known brainstorm context directory when
needed. Cleanup failure is reported and preserves the record for a later retry;
an accepted advisory result remains retained.

Every workspace opening sweeps expired abandoned runs. Private metadata records
the run kind, effective expiry and canonical clone/checkout association before
worktree creation. Expiry uses the earlier of the effective deadline and the
run-kind bound (30 minutes for judge, two hours for advisory and brainstorm).
Pre-metadata remnants use their run-kind age bound. Allocation and discovery
are serialized; an exclusive OS lock protects each live run. Recovery requires
both expiry and acquiring that run lock without waiting. Active and unexpired
runs are preserved.

Recovery inspects only owned immediate run directories, bounds discovery and
cleanup work, and checks exact Git registration membership. Unknown, malformed
or symlink entries remain untouched and produce diagnostics. Failed registration
removal retains metadata and files for the next opening; it does not broadly
prune Git registrations or delete unrelated worktrees.

## What local checks prove

`TestAdvisoryRenderedPolicySeparatesEvidenceFromDeniedRoots` uses all three real
workspace openers and the production native argument builder. Its captured
before-fix run failed for repository and context roots beneath macOS temporary
storage. The restored check compares the rendered read grants with canonical
deny roots without assuming permission precedence.

`TestAdvisoryEvidenceMainPath` exercises all three pinned checkouts through a
controlled native executable, checks evidence reads and rendered permissions,
and exercises existing durable result/receipt recovery paths. Focused tests
cover unsafe layouts, aliases, active/unexpired and abandoned runs, interrupted
creation, cancellation, malformed entries, exact registration cleanup and retry
without losing an accepted result. These are Go/Git fixtures; they do not invoke
paid providers or certify native sandbox enforcement.

The provider [permissions documentation](https://learn.chatgpt.com/docs/permissions)
describes the external profile mechanism. Enforcement is platform-specific and
Beta. This implementation avoids relying on narrower-read-versus-ancestor-deny
precedence. Command network restrictions do not block the client's model/auth
traffic or replace the existing scoped broker boundary. Catalogue parsing and
fake-client success do not establish what an installed client enforces.

## Opt-in owner verification

On each target platform, use an admitted, logged-in Codex client and run from the
repository root:

```sh
LF_TEST_REAL_CODEX=1 go test ./internal/turn \
  -run '^TestAdvisoryRealCodexEvidenceBoundary$' -count=1 -v -timeout=12m
```

`LF_TEST_CODEX_BINARY` can select an absolute client path, and
`LF_TEST_CODEX_MODEL` can select an available model (default `gpt-6-astra`).
`CODEX_HOME` may identify the logged-in client's authentication directory.
This check spends a real model turn. Keep its verbose output with the client
version, OS/architecture and outcome. It uses synthetic private fixtures and a
local HTTP probe, never production data or a production test endpoint.

The test sends a real judge workspace through the production transport. It
requires independent unpredictable values from a repository file and both
context documents, plus reported refusals for private factory state, a sibling
run, another temporary file, a synthetic private SSH file and the private Codex
home. It also probes repository/context writes and command network access;
write targets and the HTTP probe are independently checked by the test.
Verbose output retains the validated probe report and client identity, not a
complete native command transcript. Except for the independent write/network
observations, denial evidence relies on the native report. Missing or uncertain
command-level evidence must remain unverified during owner certification.

Without opt-in, the test reports `UNVERIFIED` and skips. With opt-in, missing
client/login prerequisites, a refused client family, incomplete probes or
provider failures fail as unverified rather than passing. A fake executable is
not a substitute for this check.

| Evidence | macOS | Linux |
| --- | --- | --- |
| Rendered-policy failing-before reproduction | Captured during implementation | Not captured |
| Authenticated native enforcement | Owner check pending | Owner check pending |
| Saved Plan verdict after deployment | Owner check pending | Owner check pending |

After deployment, the owner repeats `/judge --agent codex` on an existing saved
Plan. Check that it cites the supplied repository/context evidence and returns a
verdict other than “unable to assess.” A real verdict may be unfavorable; it
must be based on the supplied evidence. Retain the saved judge report and client
identity, and record missing platform evidence as unverified. Deployment and
this saved-Plan check are separate from local implementation verification.

After a client upgrade, review the supported settings/tool registry, repeat
credential-free version/catalogue checks, and repeat authenticated enforcement
checks on macOS and Linux before treating the new family as certified.
