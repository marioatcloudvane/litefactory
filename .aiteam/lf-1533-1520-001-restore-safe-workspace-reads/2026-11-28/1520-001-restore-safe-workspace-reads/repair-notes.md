# Implement repair, run 0005

Starting commit: `65c2c459b2832e1eaec53f1c5a5550911eeeeea8`.

The cleanup reader now opens `workspace.json` with `O_NONBLOCK` as well as
`O_RDONLY|O_NOFOLLOW`. Descriptor type, owner, mode and size checks still run
before decoding. This lets a FIFO be rejected without waiting for a writer.
The new regression preserves the FIFO and its directory, requires diagnostics,
and checks bounded discovery plus all three real workspace openers. Its timeout
release path prevents the old implementation from hanging the test process.
The test is included in the selected turn race list.

Two subagents wrote the production change and regression in separate files.
A third inspected the upstream fixture fix. The lead reviewed every change
and ran all tests and checks below.

## Upstream fixture finding and authority limits

The starting commit already changes `factorylibtest.SourceDir` to discover the
checkout from the test working directory before using `runtime.Caller` as a
fallback. Compared with existing `origin/main` at
`29b69ff14ee66cd6d4512b90cf9f6bbb55ac5bd8`, the helper differs only in two comment
lines; its executable code is identical to the PR #1537 fix
`7bc57360895018b5d91fd85f873141367ef8fee5`. The upstream helper regression file
is not present here. No upstream test result is claimed as this run's proof.

Before that fix, a trimmed module-relative compiler path from `runtime.Caller`
was treated as a checkout disk path. Current main-path checks explicitly use
`-trimpath` and load the checkout library successfully.

The run-rules and Implement role prohibit worker merges, and go-stack and the
Implement role prohibit worker full-suite execution. No merge, fetch, branch
switch, staging, commit, push, `make test` or full-suite run was performed.
Factory/Validate must perform the requested base synchronization and full-suite
verification through its authorized route. The required fixture executable
fix is already present, so no duplicate repair was made outside this story.

## Executed checks

- Failing-before: `go test -trimpath -count=1 -timeout=2m -run '^TestAdvisoryRecoveryRejectsFIFOWithoutBlockingOpeners$' -v ./internal/turn`, temporarily omitting only `O_NONBLOCK`: failed in discovery and all three real opener subtests, each returning only after the bounded test supplied a FIFO writer. Complete output: `checks/fifo-before.log`. The production fix was restored before all later checks.
- Focused: `go test -trimpath -count=1 -timeout=10m -run '^TestAdvisory' -v ./internal/turn`: passed in 7.576s. This includes explicit passing main-path subtests for judge, task advisory and brainstorm, rendered-policy separation, cleanup/recovery and retained results. FIFO regression passed in 0.16s. The real-Codex check explicitly skipped as UNVERIFIED. Complete output: `checks/repair-advisory-focused.log`.
- Configuration and Codex complete: `go test -trimpath -race -count=1 -timeout=15m ./internal/config ./internal/codex`: passed, 4.924s and 135.006s. Output: `checks/repair-config-codex.log`.
- Workflow complete: `go test -trimpath -count=1 -timeout=30m ./internal/turn`: passed in 819.175s. Output: `checks/repair-turn.log`.
- Workflow selected races: extracted all 250 names from `RACE_TESTS_turn` in the Makefile and ran `go test -trimpath -race -count=1 -timeout=45m -run "^(<the Makefile names joined with |>)$" ./internal/turn`: passed in 170.562s. This includes the new FIFO regression and the existing lifecycle/concurrency fixtures. Output: `checks/repair-turn-race.log`.
- Daemon complete: `go test -trimpath -count=1 -timeout=30m ./internal/daemon`: failed in 208.664s, solely `TestPlanDiscussionDaemon_RefusalsAreVisible/held`, with assertions `refused comment reached agent` and `no visible explanation`. Output: `checks/repair-daemon.log`.
- Baseline reproduction: archived the starting commit into a fresh scratch directory, ran only `go test -trimpath -count=1 -timeout=5m -run '^TestPlanDiscussionDaemon_RefusalsAreVisible$/^held$' ./internal/daemon`, then removed the scratch directory. The same two assertions failed, confirming this is pre-existing. Output: `checks/repair-daemon-baseline.log`.
- `go build -trimpath ./...` and `go vet -trimpath ./internal/turn ./internal/daemon ./internal/config ./internal/codex`: both exit 0; output file is empty on success, `checks/repair-build-vet.log`.
- `GOLANGCI_LINT_CACHE=/tmp/lf1533-repair-lint make lint PKGS='./internal/turn'`: passed with pinned v2.13.1, 0 issues. Output: `checks/repair-lint.log`.
- `gofmt -l .` and `git diff --check`: passed, no output.

## Retained limitations

No new implementation deviation was needed for this repair. The existing
bounded cancellable file-lock wait and maintenance-deadline guard exceptions
remain as recorded in the original implementation notes. Existing Go-side
instruction prose at `internal/codex/judge_arguments.go:310` remains for operator
disposition; this repair does not rewrite it.

Owner check pending: AC-002, AC-003, AC-004, AC-005. No authenticated real-Codex
enforcement on macOS/Linux or post-deployment saved Plan verdict was performed.
Fake transport and rendered policy checks do not replace those checks.
