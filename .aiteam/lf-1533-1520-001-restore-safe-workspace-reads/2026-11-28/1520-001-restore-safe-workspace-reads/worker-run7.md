# Worker continuation, run 0007

Source checked: `fb44282f18128a1ae7838553b20966caa88a5d16`.

The preceding incomplete hand-back treated factory-only synchronization as a
prerequisite for completing this worker's engineering scope. That was too broad.
Implement owns the one advisory story and its scoped checks. Run-rules reserves
merges for the factory; go-stack reserves full-suite execution for Validate.
Implement-result excludes Manual criteria from the worker done bar. Those
limits do not establish an unfinished advisory code task.

Three subagents checked the main-path proof, lifecycle/FIFO implementation, and
scope boundary in parallel. None found an unfinished advisory implementation.
No production code, test or documentation was changed in this continuation.
The lead checked their findings and ran the new checks below.

## Source identity and retained evidence

`git diff --name-only 9578aad2 HEAD` lists only the seven run-0006 evidence
artifacts. Production, test, Makefile and guide bytes are unchanged from that
snapshot. Its complete daemon test pass (147.305s), complete plan-policy race
pass (1.630s), build, scoped vet, formatting and scoped lint therefore still
describe the same source. These were executed in run 0006, not rerun or claimed
as new execution here. The old held-discussion failure is no longer an observed
failure on this source: both the focused refusal test and complete daemon
package passed in run 0006.

Compared with the run-0005 completed snapshot `ae1447f2`, the story's advisory
source, tests and guide remain unchanged. The only production change among
the relevant packages is the factory's `internal/planbrief/plan_notice.go`
repair. The workflow package was checked completely again against that
changed dependency behavior; its earlier complete test pass was not substituted
for the new run.

The broader repair associated with PR #1544 is still not an ancestor of this
branch. No merge, fetch, cherry-pick, branch switch, commit or staging was done,
and no other story's repair was duplicated. The requested main synchronization
and `make test` remain unperformed factory/Validate obligations. This report
does not claim main is integrated, the full suite passed, acceptance occurred,
or native enforcement was verified.

## New execution

- `go test -trimpath -count=1 -timeout=10m -run '^TestAdvisory' -v ./internal/turn`: passed in 7.484s. Main path passed in 4.21s, including all three real workspace openers/native fake launch paths and retained-result subpaths. FIFO discovery/openers regression passed in 0.14s. Complete log: `checks/run7-advisory.log`.
- The authenticated real-Codex check in that command explicitly skipped as
  UNVERIFIED; fake transport proves local wiring, not native enforcement.
- `go test -trimpath -count=1 -timeout=30m ./internal/turn`: complete package
  passed in 654.842s. Complete log: `checks/run7-turn-full.log`.
- Extracted the Makefile's `RACE_TESTS_turn` names and ran
  `go test -trimpath -race -count=1 -timeout=45m -run "^(<names joined with |>)$" ./internal/turn`:
  passed in 158.573s. Complete log: `checks/run7-turn-race.log`.
- Final `gofmt -l .`: passed with no output. No test failure was observed in
  this continuation's scoped executions.
- `git diff --check`: passed with no output.

## Remaining boundaries

The original bounded cancellable lock-wait and maintenance-deadline exceptions
remain recorded for review; no new deviation was introduced. Existing Go-side
instruction prose at `internal/codex/judge_arguments.go:310` remains for
operator disposition.

Owner check pending: AC-002, AC-003, AC-004, AC-005. Authenticated enforcement on
macOS/Linux and a saved Plan verdict after deployment remain unverified. These
are outside the worker completion bar and are not represented as passed.
