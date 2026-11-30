# Protected capacity fix

Owner decision: `capacity_policy: extra_lane`, five shared slots plus one
protected slot, with declared heavy-step costs unchanged. Implementation base:
43329765. No commit, push, merge, daemon restart or runtime-state edit performed.

## Change

The existing single Implement-bookkeeping lane now also admits input observation,
unit-cost retained Plan stages, judges and independent Validate reviewers.
Reusing that lane keeps workflow execution bounded at configured shared capacity
plus one, rather than adding another bookkeeping slot on top. General work first
tries shared capacity; coordinator bookkeeping retains its prior priority.

Retained graphs determine eligibility on initial graph dispatch, continuation
admission, and every activity boundary. A protected input reservation must return
to shared capacity for an ineligible activity, including a same-cost transition.
Heavy costs are never clipped. Weighted nested workflows remain shared-only;
independent reviewers have a distinct protected acquisition path. Worker joins
stay on the original pool across reservation handoffs, and shutdown waits for
protected work. The two pools share the same single protected resource.

A separate bounded Plan query prevents eight older blocked Implement/Validate
dispatches from excluding Plan from the general selection window. Existing
coordinator selection, dispatch deduplication, ticket observation and retained
capture semantics remain in use.

## Red/green evidence

`GOFLAGS=-trimpath go test ./internal/daemon -run '^TestHeavyStepAllowsInputProgress$' -count=1 -timeout=2m`

- Before: exit 1, three consecutive small-input admissions deferred with
  used=5 available=0 total=5; admission after heavy release succeeded. See red.txt.
- After: exit 0. See green.txt.

`GOFLAGS=-trimpath go test ./internal/daemon -run '^TestProtectedPlanDispatchBehindHeavyBacklog$' -count=1 -timeout=2m`

- Before the separate Plan selection: exit 1, Dispatched=0, Deferred=8.
  See backlog-red.txt.
- After: passes in daemon-focused.txt and the final race run below.

## Final targeted checks

`GOFLAGS=-trimpath go test -race ./internal/daemon -run '^(TestHeavyStepAllowsInputProgress|TestProtected.*|TestCoordinator.*|TestWeightedPool.*|TestStepReservation.*|TestRunSlots.*|TestOwedGraphStagesRunBackToBackInOneTick|TestGraphDispatchObservesLinearSessionAtItsTicketContainer|TestGraphDispatchSkipIsNeverSilent)$' -count=1 -timeout=5m`

Exit 0, daemon-final.txt. Covers bound enforcement, same-cost eligibility changes,
heavy-cost preservation, cancellation, reviewer sharing and release, pinned graph
costs, continuation admission, Plan selection past a heavy backlog, protected
worker shutdown joining, existing coordinator behavior, chaining and mocked
Linear ticket-container observation.

`GOFLAGS=-trimpath go test ./internal/turn ./internal/store -run '^(TestProtectedReviewCapacityRunsWhileSharedPoolIsFull|TestListDuePlanGraphDispatches|TestSlotCapacity.*|TestValidateReview.*)$' -count=1 -timeout=5m`

Exit 0, turn-store-focused.txt. Covers full-shared-pool parent plus protected
reviewer admission, all three reviewers progressing without duplicate execution,
capacity release, retained partial results and Plan selector ordering/filtering.

`GOLANGCI_LINT_CACHE=<fresh writable temporary directory> make lint PKGS='./internal/daemon ./internal/turn ./internal/store'`

Exit 0, pinned golangci-lint v2.13.1, zero issues (lint.txt). The initial run also
reported zero issues but could not persist cache entries in the sandbox's default
cache directory; the final run used a writable temporary cache without warnings.

`gofmt -l` on all eleven changed/new Go files produced no output.
`git diff --check` passed.

`GOFLAGS=-trimpath go build ./...` exited 0 (build.txt); no output binary or
live daemon executable was replaced.

## Limits

No production service tests, complete package suites, full repository checks,
browser checks or image builds were run. Full validation belongs to Validate.
Local tests use temporary databases and fake/local HTTP services. They do not
claim a live Linear owner-reply journey or deployment.

The protected lane admits one eligible activity at a time. It does not preempt
running small work or implement per-repository shares. The separate Plan window
is bounded; this is not a general starvation-proof scheduling queue. Existing
historical log occupancy does not prove which individual agent held each slot.

The fix is on the task branch, unmerged. The factory owns saving/publishing the
shipping review and waits for the owner's `ship` before shipping.
