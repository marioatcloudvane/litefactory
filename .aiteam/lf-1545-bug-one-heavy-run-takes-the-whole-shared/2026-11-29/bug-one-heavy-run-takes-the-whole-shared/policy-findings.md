# Run 0004: capacity-policy test expectations

All five reported failures reproduced before changes (policy-red.txt). This run changes four test files only; no runtime policy or heavy-step costs change.

- TestOwnerWaitCapacityDeferralFlagsOnlyNewInput: policy expectation. Its four shared-slot reservations left the protected slot free. Reserve five slots (four shared plus one protected); preserve both standing-wait and new-input backlog assertions.
- TestOwnerWaitFleetDeferredThenObservedOnce: same fixture error. Fill both pools; preserve all capacity/budget deferral, once-only observation and backlog-clearing assertions.
- TestReorderingListReposDoesNotChangeWhatRuns: policy expectation. Fake execution retains observation capacity, so one shared plus one protected admits two. Add a third repository, bootstrap all sessions and reset the daemon's rotation cursor. Assert exactly the first two repositories in registration order run, excluding the third; alphabetical ordering would admit a different set.
- TestFourthStartsWhenFirstFinishesNotAfterAllThreeComplete: policy expectation. Use two shared slots plus the protected slot for the original three-worker scenario. All five-comment, two-held-back, bounded refill, still-running and exact execution assertions remain intact.
- TestAQueuedCommentBehindABusySessionOccupiesNoSlot: policy expectation. Both sessions can be observed; unrelated B starts while A is held. Hold both executions, assert only their two triggers ran and another tick dispatches nothing. After release, require the queued A comment and exact once-only completion of all three comments.

The external fake executor does not run graph admission; it retains the observation reservation. These tests therefore check worker scheduling, not heavy graph eligibility. Existing protected graph tests cover activity reclassification and declared costs.

## Checks

Red and green command (exit 1 before, exit 0 afterward, 0.948s):

```sh
GOFLAGS=-trimpath go test ./internal/daemon -run '^(TestOwnerWaitCapacityDeferralFlagsOnlyNewInput|TestOwnerWaitFleetDeferredThenObservedOnce|TestReorderingListReposDoesNotChangeWhatRuns|TestFourthStartsWhenFirstFinishesNotAfterAllThreeComplete|TestAQueuedCommentBehindABusySessionOccupiesNoSlot)$' -count=1 -timeout=3m
```

Affected-file tests, five repetitions with race detector (exit 0, 57.967s; policy-race.txt):

```sh
GOFLAGS=-trimpath go test -race ./internal/daemon -run '^(TestGraphOwnerWait.*|TestOwnerWait.*|TestManagedParentsOfferedWhenDue|TestRepoBStartsWithinTheBoundedNumberOfTicksWhileRepoAIsSaturated|TestReorderingListReposDoesNotChangeWhatRuns|TestFourthStartsWhenFirstFinishesNotAfterAllThreeComplete|TestTwoCommentsOnOneIssueRunSequentiallyInOrder|TestFiveCommentsOnOneIssueOccupyExactlyOneSlot|TestAQueuedCommentBehindABusySessionOccupiesNoSlot)$' -count=5 -timeout=5m
```

`GOLANGCI_LINT_CACHE=$(mktemp -d /private/tmp/lf-1545-lint.XXXXXX) make lint PKGS='./internal/daemon'` passed with pinned v2.13.1, zero issues (policy-lint.txt). gofmt -l on all four changed Go files and git diff --check passed.

The whole daemon package was not run: the factory Bug developer instructions explicitly restrict tests to changed files/targeted tests. This is not an observed sandbox failure. The owner/factory still needs `go test ./internal/daemon -count=1 -timeout=10m` before shipping. No production tests, full repository checks, git commit/push/merge, or daemon restart performed.
