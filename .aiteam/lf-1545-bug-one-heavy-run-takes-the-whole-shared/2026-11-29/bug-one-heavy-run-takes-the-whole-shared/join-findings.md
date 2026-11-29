# Worker join regression repair (run 0003)

The owner reported a negative WaitGroup counter on candidate fbef1e18 through
offer -> runTicketPollingWorker -> runWorker. This run starts from that candidate.
The approved protected-capacity policy and declared heavy costs are unchanged.

## Cause and fix

reserveInput and reserveSession register their worker join on reservation.join.
When the shared pool is full, that is the protected pool. offer, schedule and
continuation launches attach task.capacity without setting task.slot; stopped
result recovery explicitly sets task.slot to the shared pool. runWorker used
slotOf, which ignored reservation.join, so cleanup decremented the shared
WaitGroup and leaked the protected join. This can immediately panic or decrement
another worker's count and cause its later cleanup to panic.

slotOf now prefers the recorded reservation.join. It still supports explicit
graph slots and legacy shared-pool joins when there is no recorded reservation
join. The production fix is three executable lines in worker.go. It also stays
correct when execution capacity moves from protected to shared during a worker.

The new regression calls the actual ticket-polling and guarded worker wrappers
with the task fields used by their launchers, covering unset/stale task.slot and
a protected-to-shared capacity handoff. It verifies panic-free cleanup, joined
workers, released capacity and released session ownership.

The existing ordinary dispatch test also drives a real offer of another issue
while its first worker is held. Its old assertion expected all observation to
defer behind the shared pool. It now asserts that the unrelated observation
dispatches through protected capacity and that the busy task is not duplicated.

## Evidence

`GOFLAGS=-trimpath go test ./internal/daemon -run '^TestProtectedTicketPollingWorkerJoinsReservationPool$' -count=1 -timeout=2m`

- Red: exit 1, all four subcases reproduced `sync: negative WaitGroup counter`
  (join-red.txt).
- Green: exit 0 after the production change (join-green.txt).

`GOFLAGS=-trimpath go test -race ./internal/daemon -run '^(TestProtected.*|TestHeavyStepAllowsInputProgress|TestWorkerLifecycle.*|TestWorkerDispatch.*|TestCoordinator.*|TestStepReservation.*|TestWeightedPool.*|TestRunSlots.*)$' -count=1 -timeout=5m`

- First run after the production fix failed the outdated ordinary-dispatch
  full-pool assertion (join-dispatch-policy-red.txt).
- After updating that assertion for the approved policy: exit 0, 11.417 seconds
  (join-race.txt). This includes existing lifecycle, cleanup, durable launch,
  chaining-related coordinator and protected-capacity tests.

`GOLANGCI_LINT_CACHE=<fresh writable temporary directory> make lint PKGS='./internal/daemon'`

Exit 0, pinned v2.13.1, zero issues (join-lint.txt).

`GOFLAGS=-trimpath go build ./...` exited 0 (join-build.txt).
`gofmt -l` on the three changed/new Go files produced no output;
`git diff --check` passed.

## Required external check

The requested whole-package daemon test was not run. This is an instruction
restriction, not an observed sandbox failure: the factory's Bug role explicitly
says to run only tests for the changed files. Therefore no full-package success
is claimed. The owner/factory still needs to run
`go test ./internal/daemon -count=1 -timeout=10m` before shipping.

No production service tests, commits, pushes, merges or daemon restarts were
performed. The fix remains on the task branch for a fresh factory shipping
review; the reported owner-side whole-package gate remains outstanding.
