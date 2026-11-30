# Diagnose-first repair, run 0008

Starting commit: `377f73e231d93ab60766104d5e6913c6d7c23124`.
Three subagents built failure diagnostics, denied-private-state regressions and
test-output retention in parallel, in separate files. The lead reviewed every
change, repaired the shared turn/Codex fixtures and ran all checks below.

## Observations before the behavioral repair

1. `go test -trimpath -count=1 -timeout=5m -run '^TestJudgeAmbiguousPublicationRemainsPendingWithoutRerun$' -v ./internal/daemon` passed in the worker sandbox (1.300s). This did not reproduce the reported Validate failure. Log: `checks/run8-daemon-isolated-before.log`.
2. Attempted the Codex check launcher with an explicit `lf-bug-checks` profile: read-only filesystem root, writable checkout/temp/build caches, factory-home denial, and local-binding network permission. The nested launcher failed before Go started: exit 71, `sandbox-exec: sandbox_apply: Operation not permitted`. Log: `checks/run8-check-sandbox-before.log`. This is unavailable native check execution, not a failed test or passing sandbox proof. No unisolated fallback or permission widening was used.
3. Added failure-only diagnostics to the publication fixture, preserving its assertions and successful behavior. On failure it retains the full worker log, request records and every `ListJudgeAttempts` result/error. Reads during cleanup have a separate bounded context.
4. Reproduced a concrete filesystem-denial condition using a synthetic operator HOME. Its `.litefactory` alias points below an owned mode-000 directory; both metadata access and alias canonicalization are verified to return permission denied. This is a controlled POSIX denial, not the native Validate sandbox. The wrapper invokes the unchanged publication test.

The controlled failing command was:

```sh
go test -trimpath -count=1 -timeout=5m \
  -run '^TestJudgeAmbiguousPublicationWithUnreadablePrivateRoot$' \
  -v ./internal/daemon
```

It failed at the launch assertion, not the report-persistence assertion:
`assessment launches=0`. The full original assertion, including its request
record, is retained without tail extraction in
`checks/run8-private-root-before.log`. That file also retains the full fixture
worker log and `judge request 1 attempts: []; error: <nil>`.

The first error returned by the judge service and logged by the worker was
`judge deny root: lstat …/inaccessible/state: permission denied`. The request
exists with no saved report; no assessment attempt was started. This matches
workspace validation failing before provider launch. It establishes the cause
of the controlled reproduction. Because native nested checks were unavailable,
it does not establish that this was the only cause of the owner's native run.

## Evidence-supported repair

The controlled judge fixtures previously depended on the actual operator's
private-directory topology. A check sandbox can deny metadata reads in that
state, while the host permits them. The advisory validator deliberately
resolves deny roots and fails closed on permission errors.

The daemon, turn and Codex test helpers now allocate a separate owned operator
HOME beside their evidence fixtures. It is distinct from the evidence grant
and the short private broker home. This removes host-private-state dependence
from controlled fixtures. Production validation, permission grants, transport,
workspaces and result behavior were not changed.

The daemon regression first requires production workspace validation to refuse
the inaccessible alias. It then runs the original publication/restart test
through its isolated fixture. Both daemon and three-caller workflow regressions
verify the external private path is still unreadable afterward. Original
launch-once, saved-report, ambiguous-publication and restart assertions are
unchanged. Two failure messages were shortened to counts/read errors and
request IDs/report sizes; full records remain in failure diagnostics.

## Diagnosable test tails

`scripts/test-summary` is a small stdlib Go command built once by `make test`.
All three existing Go test invocations retain their flags and now run through
it. It streams combined output, preserves the child exit status, and repeats
the first default Go-output failure block at exit. The recap is bounded below
3 KiB, with an explicit truncation marker and the failure identity last.
Build-error and panic fallbacks are covered as well.

This retains full ordinary-sized assertions after later package noise. It
does not promise full oversized diagnostics, reconstruct verbose pre-header
interleaving, or overcome the existing 4 MiB check-output cancellation limit.
The raw failing reproduction remains retained separately. The shorter fixture
assertions make the named launch/persistence failures fit the recap.

A standalone probe emitted an early failure followed by 2,000 later package
lines. The wrapper retained the full assertion and identity in the final
3,000 bytes and preserved child status 3. Logs:
`checks/run8-output-tail-probe.log` and
`checks/run8-output-tail-probe-tail.log`.

## Executed verification

- Focused daemon fixtures after repair: `go test -trimpath -count=1 -timeout=10m -run '^TestJudge(AmbiguousPublication|Owner|Native|Configuration)' -v ./internal/daemon` passed in 2.248s. Log: `checks/run8-daemon-focused-after.log`.
- Focused advisory checks: `go test -trimpath -count=1 -timeout=10m -run '^TestAdvisory' -v ./internal/turn` passed in 14.588s, including the original main path and its denied-private-state wrapper. Authenticated real-Codex verification explicitly skipped as UNVERIFIED. Log: `checks/run8-advisory-focused.log`.
- Complete daemon: `go test -trimpath -count=1 -timeout=30m -v ./internal/daemon` passed in 193.522s. Full verbose log: `checks/run8-daemon-full.log`.
- Daemon publication fixtures with race instrumentation: `go test -trimpath -race -count=1 -timeout=10m -run '^TestJudge(AmbiguousPublication|OwnerBare)' -v ./internal/daemon` passed in 5.037s. Log: `checks/run8-daemon-race.log`.
- Complete Codex: `go test -trimpath -race -count=1 -timeout=15m ./internal/codex` passed in 134.329s. Log: `checks/run8-codex-full.log`.
- Complete workflow: `go test -trimpath -count=1 -timeout=30m ./internal/turn` passed in 744.977s. Log: `checks/run8-turn-full.log`.
- Selected workflow race checks: the 250 tests from `RACE_TESTS_turn`, plus `TestAdvisoryEvidenceMainPathWithUnreadablePrivateRoot`, ran with `go test -trimpath -race -count=1 -timeout=45m -run "^(<selected tests>|TestAdvisoryEvidenceMainPathWithUnreadablePrivateRoot)$" ./internal/turn` and passed in 192.206s. Log: `checks/run8-turn-race.log`. This started only after the complete non-race workflow run finished.
- Complete output-helper tests on final source: `go test -trimpath -race -count=1 -timeout=5m ./scripts/test-summary` passed in 2.368s. Cases cover chunking, later noise, oversized assertions, build errors, harmless compiler warnings before real failures, panic output and child statuses. Compiler warning candidates are discarded on a matching passing package summary or replaced by an actual named failure. Log: `checks/run8-summary-tests-final2.log`.
- `go build -trimpath ./...` and scoped vet for daemon, turn, Codex and the output helper passed. Final-source log: `checks/run8-build-vet-final.log`.
- Scoped pinned lint initially reported the wrapper's intentional argv-forwarding subprocess call. A narrow suppression documents that the operator-supplied Makefile command is passed as argv, never shell source. Final pinned v2.13.1 lint over all four packages passed with 0 issues. Logs: `checks/run8-lint.log`, `checks/run8-lint-final2.log`.
- `make -n test PKGS='./scripts/test-summary' TEST_TIMEOUT=5m` checked the recipe wiring without executing the target. Log: `checks/run8-make-test-dry-run.log`.
- Final `git diff --check` and `gofmt -l` over all changed Go files passed with no output.

The Implement role forbids worker full-suite execution; no `make test`,
`make check` or whole-module test run was executed. The actual native Validate
sandbox and full suite remain for the authorized factory/Validate route.

No new implementation deviation was needed. Existing bounded cancellable
lock-wait and maintenance-deadline exceptions remain. Existing Go-side
instruction prose at `internal/codex/judge_arguments.go:310` remains for operator
disposition.

Owner check pending: AC-002, AC-003, AC-004, AC-005. Paid/native Codex enforcement
on macOS/Linux and a saved Plan verdict after deployment remain unverified.
