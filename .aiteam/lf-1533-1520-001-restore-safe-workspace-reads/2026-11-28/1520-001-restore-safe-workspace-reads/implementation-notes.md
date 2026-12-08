# Implementation evidence

Story: story-001, frozen revision
`0bba9b02947a0e8d1a91770f4d5602612d79086cf7d7484e861c6afc48467a7d`.
Starting commit: `495b6ac0670d5d8b7405ea6bf038def3d904376a`.

Three subagents built policy/regression, lifecycle, and main-path/integration
coverage in parallel. The lead reviewed every changed file, migrated broker
fixtures, wired diagnostics, updated the evidence guide and ran final checks.
T-001 failing evidence was captured before production changes; dependent work
then used those findings. The main-path test was developed alongside the code.

## Delivered behavior

- O-01/O-03: all three real openers use the shared private advisory lifecycle,
  retaining pinned checkout/context formats and existing result/replay behavior.
- O-02: canonical read grants are checked against the rendered deny roots;
  symlink, missing-ancestor and case-insensitive aliases are covered. Missing
  protected components use conservative case comparison to fail closed.
- O-04: expiry plus OS run locks protect live/unexpired runs; serialized,
  bounded recovery removes exact Git registrations before files. Partial
  creation, paging, malformed entries, cancellation and cleanup retry are covered.
- O-05: `policy-failing-before.log` captures all three original rendered-policy
  overlaps. `policy-restored.log` records the restored regression. The new
  main-path test uses the native fake transport plus retained-result fixtures.

N-01/N-02/N-03 remain excluded: no Git-history grant, Claude workflow sandbox
change, or Claude transport change. K-01/K-02/K-03 are retained in the code:
private data/write/network restrictions; original judge context names/prompt
facts; private 0700 workspaces and normal cleanup with exact registration removal.
Manual acceptance remains with Validate/owner, not this implementation report.

## Executed checks

Final complete package results:

- Configuration: `go test -race -count=1 -timeout=10m ./internal/config`
  passed (6.961s).
- Codex: `go test -race -count=1 -timeout=10m ./internal/codex`
  passed (138.063s).
- Turn: `go test -count=1 -timeout=30m ./internal/turn` passed on the final
  source (708.212s). The selected Makefile race checks passed (164.953s), using
  `go test -race -count=1 -timeout=45m -run "<RACE_TESTS_turn anchored selection>" ./internal/turn`.
  The selection is the repository's full current turn race list, including the
  three new lock/concurrency entries.
- Daemon: `go test -count=1 -timeout=30m ./internal/daemon` completed
  (212.649s), with the sole failure
  `TestPlanDiscussionDaemon_RefusalsAreVisible/held`.
- Baseline comparison: extracted the starting commit with `git archive` into a
  temporary directory outside the worktree, ran only
  `go test -count=1 -timeout=5m ./internal/daemon -run '^TestPlanDiscussionDaemon_RefusalsAreVisible/held$'`,
  and removed the temporary copy. It failed identically: “refused comment reached
  agent” and “no visible explanation”, at the same two assertions. This is
  pre-existing and was not repaired.
- Scoped lint for configuration/Codex/turn/daemon passed with zero issues after
  fixing new findings. Its initial cache location produced sandbox write warnings;
  those did not prevent the zero-issue result. The final turn-only lint uses a
  writable temporary cache.
- Repository build passed. Scoped `go vet ./internal/config ./internal/codex ./internal/turn ./internal/daemon` passed. Formatting and `git diff --check` passed.
- Focused canonical/layout/native policy tests, lifecycle/recovery tests and
  lifecycle race tests passed during development. The macOS case-insensitive
  filesystem alias test ran and passed (not skipped).
- Focused main-path, result-cleanup/retry and independent live-probe failure
  retention tests passed. The opt-in authenticated Codex test was skipped and
  remains unverified; no paid/native model verification was performed.

The first complete turn run (792.704s) found the remaining workflow fixture's
old temp placement and the deadline guard's missing advisory-maintenance
exception. Both were corrected and their focused repair checks passed (2.417s).
The intermediate complete run passed (729.029s). After final opt-in probe
hardening, the final complete run passed again (708.212s); the new fixture layout
and independent failure-retention checks passed as well (0.819s). The real client
check explicitly skipped as UNVERIFIED. No complete run was stopped, and no two
test runs of the same package overlapped. The Makefile race selection includes
the new concurrent-opening and discovery-lock tests.

## Deviations

Chose a finite cancellable nonblocking-flock contention wait below the daemon
(`internal/turn/advisory_workspace.go:207`). Blocking flock could outlive context
cancellation; rejecting contention would break concurrent serialized openings.
This is a narrow exception to CONC-6's below-daemon retry rule, limited to lock
acquisition, with no provider retry or additional goroutine.

Scoped the existing no-ambient-deadline structural guard to explicitly allow the
approved bounded private advisory allocation/cleanup functions
(`internal/turn/gate_test.go:347`). Ordinary task clone gates and fetch/merge/push
critical sections retain their deadline protection. The first complete package
run exposed this previously unlisted guard interaction; its focused repair check
passed.

## Existing standards finding

The unchanged bundled-model probe instruction at
`internal/codex/judge_arguments.go:310` (“Read only the installed bundled model
catalogue.”) is the approved known Go-side instruction-prose violation. It remains
for operator disposition; this story added no agent behavior prose to Go.

## Pending external evidence

Owner check pending: AC-002, AC-003, AC-004, AC-005.
The guide documents opt-in real Codex checks on macOS and Linux and the
post-deployment saved-Plan `/judge --agent codex` check. Neither native platform
enforcement nor deployment nor a saved-Plan verdict is claimed here.
