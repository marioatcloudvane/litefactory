# Shared capacity starvation investigation

Base: c88501ae. No runtime or configuration changes made.

## Reproduction

The adjacent Go test was temporarily installed in internal/daemon and run with:

`GOFLAGS=-trimpath go test ./internal/daemon -run '^TestHeavyStepAllowsInputProgress$' -count=1 -timeout=2m`

Exit 1; complete output is in red.txt. Three consecutive calls to reserveInput
failed with used=5, available=0, total=5 while a heavy reservation remained
active. Admission after heavy.Release succeeded. A free Implement coordinator
lane did not help. This is a deterministic admission-level reproduction, not a
live Linear end-to-end run. It models the reported five-slot reservation; it
does not establish the exact composition of historical occupancy.

The test is retained here, outside the normal package suite, pending a policy
decision. To repeat, copy it into internal/daemon with its current filename and
run the command above. No fix or green run is claimed. gofmt -l on the retained
test produced no output. Package suites and lint were not run: no production
package changes remain. No live service tests were run.

## Cause and evidence

- internal/daemon/pool.go acquire and replace admit full declared costs whenever
  they fit. The pool stores only occupancy, without task or repository ownership.
- internal/daemon/capacity.go reserveInput uses that same shared pool exclusively.
- internal/daemon/graph_dispatch.go graphStepSlot reserves the coordinator lane
  for non-agent Implement coordinator work, not ordinary Plan input or agents.
- internal/turn/step_capacity.go reads pinned costs; nested execution also uses
  the shared pool. Fairness must cover initial admission, replacement and nested
  acquisition, not just one dispatcher path.
- docs/guides/workflow.md explicitly retains full step costs until activity and
  cleanup finish and disclaims a starvation guarantee. History 31a11e6f introduced
  the weighted policy. Retained captures are deliberately independent of updated
  team source.
- Current source gives Implement workers three slots; model tier alone does not
  imply five slots. Validate source has no explicit five-slot budget. Therefore
  log occupancy alone cannot establish that one agent held all five: retained
  costs and concurrent/nested reservations could explain it.
- Read-only daemon log inspection confirms cockpit and infra input deferrals at
  2026-11-28T20:31:25+01:00 with used=5 and total=5, and run preparation entries
  for 4597 at 20:31:26 and 4600 at 20:49:33 local time. No production data changed.

## Decision required

This needs a new fairness policy rather than correction of a broken existing
limit. Simply refusing cost-five work with a cap of three or four would strand
it; lowering mutable source costs would not repair retained captures or bound
the aggregate consumption of related workers.

Options: add one protected lane for short Plan/review work alongside the five
shared slots (six aggregate slots); keep five total with a protected slot and
explicit revised treatment of oversized and nested heavy work; or introduce
per-repository shares. Recommend the additional protected lane if the sixth slot
is acceptable, since it preserves existing weighted costs. Its eligibility and
reservation handoff must cover the whole small-step path, not just observation.
The strict-five alternative changes effective capacity available to heavy work;
per-repository shares require ownership accounting and a broader policy.
