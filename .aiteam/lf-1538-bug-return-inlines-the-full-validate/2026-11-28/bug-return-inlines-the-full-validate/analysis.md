# Return prompt overflow analysis

Confirmed against baseline b220cff3. No production change has been made.

## Observed evidence

Read-only inspection of recorded story #1512 run metadata:

- 0005: prompt 4,562,162 Unicode characters, exit 1.
- 0006 and 0007: prompt 4,562,263 Unicode characters, exit 1.
- 0007 stderr reports `input_too_large`, max_chars 1048576, actual_chars 4562263.
- Parsed worker handoff contains `reviewed_return.Context`, with the full State and Frozen values. Parsed Context is 4,266,122 characters; parsed Explanation is 896 characters; story body is 59,969 characters. These decoded character counts differ from encoded JSON byte counts in the issue; the total prompt and provider error match exactly.

No live provider or production database test was run. Logs were inspected without modifying runtime state or copying the owner's full prompt here.

## Cause

`internal/turn/implement_steps.go:691` marshals `implementWorkerContext`, whose ReviewedReturn field is a pointer to the entire `store.ValidateReturn`. Its Context string is the serialized `reviewedReturnContext` containing complete ValidateState and frozen story revisions. JSON embeds that string again, escaping it. This duplicates large retained evidence and unrelated story contracts in the prompt.

The same function's coordinator branch (line 659) directly appends returned.Context before allocation. Both paths need attention. The full database record is also used by returnSelection to validate story selection; deleting retained Context globally would break that purpose and lose audit evidence. Projection must happen at the prompt boundary.

The behavior originated in commit a2bc55d7. `TestOwnerReturnPassingSharedWorkMainPath` currently asserts that the selected worker receives `story-002` and `A passed suite command covers it.` from the full reviewed state. That assertion must be replaced with reference/preservation checks as part of a repair.

`agent.Request.Validate` and `codex.Runner.Run` do not check this prompt's character limit before native execution. Codex's nonzero exit becomes the generic `coding agent exited with status 1`; the ordinary worker failure budget allows three attempts. A provider-independent admission policy, character-count definition and nonretryable refusal behavior do not currently exist here.

## Reproduction

The retained `reproduction_test.go.txt` was temporarily installed as `internal/turn/validate_return_prompt_regression_test.go` and formatted with gofmt. It uses the actual worker context type and a synthetic 4,251,552-character validation reason. Run:

```
go test ./internal/turn -run '^TestReviewedReturnPromptExcludesRetainedState$' -count=1 -timeout=2m
```

Exit 1, with output:

```
--- FAIL: TestReviewedReturnPromptExcludesRetainedState (0.02s)
    validate_return_prompt_regression_test.go:31: worker context alone is 4252750 ASCII characters, exceeding Codex's 1048576-character input limit
    validate_return_prompt_regression_test.go:42: reviewed_return embeds the full retained Context; want only explanation and review references
FAIL
FAIL github.com/cloudvane/litefactory/internal/turn 3.564s
FAIL
```

The reproduction isolates serialization; it does not launch Codex or exercise scheduling. The recorded runs independently establish the actual provider rejection. The failing test was moved to this analysis artifact so the normal suite is not left deliberately broken.

No green run exists: this is analysis, without a repair. No package suite, linter or full check was run; no production package remains changed.

## Recommended scope

First repair both return prompt paths with explicit projections: preserve the owner's explanation, reviewed commit, report revision and instance reference, plus only necessary finding references and compact story identities for coordinator allocation. Keep complete review evidence in storage and the worker's approved story contract intact. Test a large stored review, both handoff paths, and unchanged selection/audit retention.

Treat a general pre-launch input budget and nonretryable refusal as a separate policy decision. It must define provider scope, Unicode/byte accounting, composed/resumed/fallback prompt coverage and the visible stop behavior. It must not silently truncate approved contracts or owner guidance. The owner can instead choose to address compaction and admission policy together; this is larger than the local serialization repair.
