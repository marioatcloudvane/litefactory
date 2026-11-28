# Compact return handoff repair

Owner selected compact_first on run 0002. General prompt admission limits are outside this repair.

Both handoffs now project an explicit review reference (Validate instance, report revision, reviewed commit) and the complete owner explanation. The coordinator additionally receives frozen story keys and titles for allocation, with the existing State.Stories fallback when no frozen revisions exist. All prompt data is JSON-escaped. Worker guidance and its approved contract remain intact. Full ValidateReturn.Context remains unchanged in storage, available to the factory's existing selection and audit paths.

The existing end-to-end return test no longer requires full assessment text in a worker prompt; it checks the review reference and rejects copied review fields. The added database-backed regression exercises both production handoff branches with a multi-megabyte review, a large unrelated frozen story body, Unicode and a closing-note tag in owner guidance. It checks preserved explanation, instance/report/commit references, worker contract and guidance, allocation identities, retained Context equality and unchanged selection.

## Red evidence

Before production changes:

```
go test ./internal/turn -run '^TestReviewedReturnHandoffsExcludeRetainedState$' -count=1 -timeout=2m
```

Exit 1. Coordinator handoff: 4,621,783 bytes; worker handoff: 4,622,720 bytes. Both contained full review evidence and lacked the compact reference fields. Coordinator guidance also escaped its note frame. The complete failing output was:

```
--- FAIL: TestReviewedReturnHandoffsExcludeRetainedState (0.52s)
    --- FAIL: TestReviewedReturnHandoffsExcludeRetainedState/coordinator (0.01s)
        validate_return_prompt_regression_test.go:73: handoff is 4621783 bytes; retained review must not enter prompt
        validate_return_prompt_regression_test.go:73: full review evidence entered prompt
        validate_return_prompt_regression_test.go:73: owner guidance escaped the data frame
        validate_return_prompt_regression_test.go:73: unexpected end of JSON input
    --- FAIL: TestReviewedReturnHandoffsExcludeRetainedState/worker (0.01s)
        validate_return_prompt_regression_test.go:92: handoff is 4622720 bytes; retained review must not enter prompt
        validate_return_prompt_regression_test.go:92: full review evidence entered prompt
        validate_return_prompt_regression_test.go:92: unexpected end of JSON input
FAIL
FAIL github.com/cloudvane/litefactory/internal/turn 1.155s
FAIL
```

## Green evidence

After the repair (and strengthening the fixture with a large sibling contract and complete worker-contract checks):

```
go test ./internal/turn -run '^(TestReviewedReturnHandoffsExcludeRetainedState|TestOwnerReturnPassingSharedWorkMainPath|TestReviewedReturnSelectionRejectsUnclearSplitAndKeepsNamedFallback)$' -count=1 -timeout=3m -v
```

Exit 0, all three tests and their subtests passed, package time 2.784s. Coordinator handoff: 506 bytes; worker handoff: 759 bytes. These are fixture handoff sizes, not total production agent prompt sizes.

`make lint PKGS='./internal/turn'` exited 0 with 0 issues. The sandbox denied writes to the linter cache, generating cache-persistence warnings; analysis completed successfully. `go build ./...` exited 0. `gofmt -l` on all four changed Go files and `git diff --check` emitted nothing.

Per the run's targeted-test restriction, no full package suite or repository full check was run; Validate owns the full check. No paid provider, production database or live service tests were run. The production story has not been restarted, and this local repair does not establish deployment or recovery of #1478/#1512.

The fix is ready in the task worktree for the factory to save and publish through shipping review. No commit, push, merge, deployment or separate issue creation was performed by this worker.
