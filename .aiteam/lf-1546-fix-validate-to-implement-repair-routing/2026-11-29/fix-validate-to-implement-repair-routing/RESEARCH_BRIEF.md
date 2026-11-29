# Research brief — #1546 Fix Validate-to-Implement repair routing, execution authority and evidence handoff

Status: waiting on owner answers q1–q2. Base commit: `c88501ae`.

## Outcome ledger

### S-01 mode=bug+change, size=large — routing is broken at a known source line (bug); fixing it means changing how Validate classifies and hands back findings (change). Several independent parts; Plan should split them. (agent's call)

### O-01 Each reopened story receives only its own findings and only checks it is allowed to run (agent's call; issue AC 1)
A story's handback text names only findings that belong to that story and suite failures attributed to that story's changed files. It never asks the worker to run the full suite or edit another story's code.

### O-02 Suite failures are attributed per failure, not broadcast (agent's call; issue AC 1)
Each handed-back suite failure is attributed to one story when all its locations lie in files that story's merge commit changed. A failure with no locations, or locations owned by several stories, is an integration failure and goes to the integration route decided in q1.

### O-03 Unverified criteria are evidence tasks, not code repairs (pending q2; issue AC 3)
An "unverified" criterion (awaiting owner check, no failing evidence) is not sent to a story worker as "fix it". How it is handled is decided in q2.

### O-04 Handback text is checked against the worker contract before launch (agent's call; issue AC 2)
Before a reopened story is dispatched, the factory refuses or reroutes a handback whose instructions conflict with the story-worker contract (full suite/full check commands, edits outside the story). Nothing widens the worker's permissions silently. The refusal is shown in the Validate report.

### O-05 Reopened workers get their prior evidence bound (agent's call; issue AC 3)
A reopened story's "retained story evidence references" carry its last snapshot, implementation digest, criteria and retained checks, marked as prior (not fresh). Evidence whose inputs changed (branch moved to the tested commit) is marked stale and must be re-run.

### O-06 Identical blocked outcomes stop retrying (agent's call; issue AC 4)
When a story attempt ends blocked or incomplete with the same reason on an unchanged head and unchanged guidance as the previous attempt, the story parks at once instead of spending the remaining attempts. Branch, edits and evidence are kept. An owner resume with the same guidance on an unchanged head is refused with a clear note.

### O-07 Acceptance still needs a full Validate pass on the merged snapshot (agent's call; issue AC 5)
After repairs merge, Validate reruns on the new feature head (exists today) and no missing or failing evidence counts as passed. A regression fixture shaped like MAR-139 (5 stories, failures in story-005 files, unverified criteria in story-001/004) proves O-01..O-04.

### N-01 Repairing Cockpit itself (owner said: "Out of scope: repairing Cockpit itself")
### N-02 Relaxing authorization or story-scope controls (owner said: "relaxing authorization controls")
### N-03 Starting implementation now (owner said: "approving/starting an implementation now")
### N-04 Generic command deny enforcement (#1478) and an isolated full-test runner (#1503) — related, tracked separately; this work only refuses contradictory handback text. (agent's call)

### K-01 `/return` (one responsible story, compact references, #1538) keeps working unchanged. (agent's call)
### K-02 The story-worker rules "never run the full suite" and "work only on your story" stay as they are. (owner said: "Preserve story scope restrictions")
### K-03 Validate's own repair round (bounded, on the tested commit, retained candidate on over-limit) keeps its bounds and adoption rules unless q1 says otherwise. (agent's call)
### K-04 Replay safety of `/validate-implement` (one schedule per instance+commit, idempotent reopen) stays. (agent's call)
### K-05 Released team versions are immutable; any team-guidance change ships as a new team release. (agent's call)

## Root cause (observed in code)

The MAR-139 symptom is reproduced by reading the code; no live run was replayed.

1. **Suite failures are broadcast to every reopened story.** `validateImplementGuidance` appends the whole handback failure list to every target with "The full suite still fails … Fix any of these failures that lie in this story's code", including each failure's suite command and objective. [validate_implement.go L193-L219](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_implement.go#L193-L219). It is called once per target in [L362-L363](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_implement.go#L362-L363). So story-001 and story-004 got story-005's mail/ledger/finance failures.
2. **Single-story attribution only exists when no story has findings.** `suiteOnlyTarget` matches failure locations to a story's merge-commit files, but only in the suite-only case [L66-L139](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_implement.go#L66-L139). With 35 unverified criteria, every story with findings became a target and the attribution never ran.
3. **Unverified criteria count as code repairs.** `implementBlocks` treats `awaiting owner check` (status unverified) the same as a failed criterion [L53-L63](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_implement.go#L53-L63); state mapping in [validate_state.go L256-L290](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_state.go#L256-L290). The handback text calls them "failed criterion".
4. **The handback contradicts the worker contract.** The story worker must never run the full suite and must work only on its story [story-worker.md L26-L27](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/implement/story-worker.md#L26-L27). Nothing checks the handback against this before launch, so workers correctly parked.
5. **Reopened workers get an almost empty evidence binding.** The worker's result scope binds only the story revision hash; SnapshotID, ImplementationDigest, Criteria and Checks are empty [implement_steps.go L428-L432](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/implement_steps.go#L428-L432); the prompt prints exactly this as "Authoritative retained story evidence references" [result_finalization.go L69-L79](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/result_finalization.go#L69-L79). Inferred: this is story-004's "empty retained source/execution evidence bindings".
6. **Retries have no progress check.** The budget is a plain count of 3 attempts, reset on owner resume and on reopen [implement_steps.go L133-L146](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/implement_steps.go#L133-L146), [store MaxImplementAttempts](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/store/implement_stories.go#L83). Identical impossible tasks are re-run.

## Existing pieces to reuse
- Validate repair round: bounded fix on the exact tested commit, handback with per-failure objective, retained candidate [validate_repair.go](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/validate_repair.go), role [validate-repair.md](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/validate/validate-repair.md).
- `/return` with one selected responsible story [implement_return.go](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/implement_return.go).
- Sync resolver: a coordinator-role agent that already edits the feature branch (CoordinatorRole in agentresult Context).
- Validate auto-reruns on a new feature head (commit 4a9d8860 note; daemon test TestValidateAutoStartOffersEachFinishedParentOncePerHead).

## Impact analysis
- **Touched:** internal/turn validate_implement.go, validate_state.go (finding classes), validate_resolve.go and validate_report*.go (wording, refusal), implement_steps.go (evidence binding, budget/no-progress), store implement_stories (attempt reason/fingerprint; possibly a column — needs a migration check), team sources base-team implement/validate roles if guidance wording changes, plus regression tests in internal/turn.
- **Depends on it:** `/validate-implement` command, Validate report Next lines, Implement coordinator schedule, all four stack validate.dot graphs (owner_implement node).
- **Superseded:** the broadcast block of suite failures in the handback text; the "failed criterion" label for unverified items.
- **Data and compatibility:** stories already reopened with old guidance keep it (no rewrite). A new ledger field for the last-failure fingerprint, if chosen, needs a forward migration. Graph changes need a new team release (K-05).

## Open questions (for owner)
- q1: where integration failures (not attributable to one story) go.
- q2: how unverified criteria are handled.
