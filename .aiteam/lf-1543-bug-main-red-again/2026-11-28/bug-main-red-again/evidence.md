# Bug #1543 evidence

Cause: commit 1bc10c1c expanded the retry exception to `Blocked()` in both
`PlanReplyReason` and `ApplyOwnerReply`. That predicate includes decision and
lifecycle holds, not just held writes. With an open review, ordinary input could
therefore reach the agent without a refusal, and consume the wait.

Fix: share a narrow held-write predicate (EffectHold or EffectHolds, with neither
Hold nor LifecycleHold). Keep waitless recovery unchanged. In ApplyOwnerReply,
reject remaining blocked waits before normal feedback can consume them. Both
parent and child daemon paths and turn admission use the shared reply policy;
search found no other copy of this retry exception.

## Executed checks

- RED: `go test ./internal/daemon -run 'TestPlanDiscussionDaemon_RefusalsAreVisible/held' -count=1 -timeout=3m` — exit 1, refused comment reached agent and no visible explanation. Full output: daemon-red.log.
- RED: `go test ./internal/planbrief -run 'TestPlanWorkflow_(OpenWaitHoldRetryBoundary|OfferedRetryOnHeldStoryWithOpenWait)' -count=1 -timeout=2m` — exit 1. Five refusal cases accepted input and consumed the wait. Full output: policy-red.log.
- GREEN: same planbrief command — exit 0, 0.352s. Both newly added boundary cases and existing held-write retry test passed.
- GREEN: same daemon held command — exit 0, 0.569s. Output: daemon-green.log.
- GREEN: `go test ./internal/daemon -run 'TestPlanDiscussionDaemon_RefusalsAreVisible' -count=1 -timeout=3m` — exit 0, 0.865s; held, stale, closed, retired and blocked-upstream cases passed.
- GREEN: `go test -trimpath -race ./internal/planbrief -run 'TestPlan(Workflow|ReplyReason|NoticeState|EffectHolds|Lifecycle)' -count=1 -timeout=3m` — exit 0, 1.403s.
- `make lint PKGS=./internal/planbrief` — pinned golangci-lint v2.13.1, exit 0, zero issues; cache-write warnings. Repeated with GOLANGCI_LINT_CACHE pointing to a writable temporary directory: exit 0, zero issues, no warnings.
- `gofmt -l` on all four changed Go files — no output.
- `git diff --check` — exit 0.

No full repository check or full package suite was run: the Bug role limits
execution to focused tests and leaves the full check to Validate. All fixtures
were local; no production services were used. Changes are uncommitted in the
task worktree for the factory to save and publish for shipping review.
