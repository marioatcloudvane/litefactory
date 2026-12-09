# Story-004 build contract (shared by all subagents)

Story: failure triage, flaky quarantine, nightly multi-seed run, Validate report sections.
Story-003 (already merged) built: implement.dot test nodes, internal/turn/implement_suite.go
(suite_after_merge, merge_gate, regression_report), implement_testprep.go (test_prepare,
tests_saved, handoff facts), internal/store/implement_suite_runs.go.

## Graph (implement.dot) — owner: agent B

```
suite_after_merge [lf_outcomes="clean,regression,flaky,retry"]   // flaky: clean run that has possibly-flaky tests not yet quarantined
suite_after_merge -> triage            [regression]
suite_after_merge -> triage            [flaky]
triage        [lf_action="lf_agent", lf_outcomes="success,failed", lf_agent_markdown="test-manager",
               lf_skills="implement-triage,implement-result,{{stack_skill}}", lf_model_tier="flagship", lf_budget="15"]
triage        -> triage_route      [success]
triage        -> regression_report [failed]
triage_route  [lf_action="lf_implement_triage", lf_outcomes="test_wrong,product_wrong,spans_stories,quarantined,retry", lf_source="triage"]
triage_route  -> test_fix          [test_wrong]
triage_route  -> product_fix       [product_wrong]
triage_route  -> regression_report [spans_stories]   // owner stop until #1546 repair step exists
triage_route  -> merge_gate        [quarantined]
triage_route  -> regression_report [retry]           // unusable verdict: owner
test_fix      [lf_agent test-engineer, skills implement-test-engineer,implement-result,{{stack_skill}}, balanced, budget 60]
test_fix      -> test_fix_saved [success]; test_fix -> regression_report [failed]
test_fix_saved [lf_action="lf_implement_tests_saved", lf_outcomes="saved,refused,blocked", lf_source="test_fix"]
test_fix_saved -> suite_after_merge [saved]; -> test_fix [refused]; -> regression_report [blocked]
product_fix   [lf_agent story-worker, lf_standards="story-worker", skills implement-result,{{stack_skill}}, flagship, budget 120]
product_fix   -> product_fix_saved [success]; product_fix -> regression_report [failed]
product_fix_saved [lf_action="lf_implement_fix_saved", lf_outcomes="saved,refused,blocked", lf_source="product_fix"]
product_fix_saved -> suite_after_merge [saved]; -> product_fix [refused]; -> regression_report [blocked]
// nightly (Go steps by agent C, edges by agent B)
await         -> nightly_due  [go]
nightly_due   [lf_action="lf_implement_nightly_due", lf_outcomes="due,done"]
nightly_due   -> nightly_suite [due]; nightly_due -> merge_gate [done]
nightly_suite [lf_action="lf_implement_nightly", lf_outcomes="clean,failed,retry"]
nightly_suite -> merge_gate [clean]; -> triage [failed]; -> merge_gate [retry]
```

## Typed verdict — owner: agent B (internal/agentresult)

`agentresult.Implement` gains `Triage *ImplementTriage \`json:"triage,omitempty"\``:

```go
type ImplementTriage struct {
    Verdict   string   `json:"verdict"`             // test_wrong | product_wrong | spans_stories | flaky
    Tests     []string `json:"tests"`               // failing test ids this verdict covers (>=1)
    Reasoning string   `json:"reasoning"`           // always required
    Behaviour string   `json:"behaviour,omitempty"` // product_wrong: required
    Criterion string   `json:"criterion,omitempty"` // product_wrong: required (AC-nnn, story key optional)
    Location  string   `json:"location,omitempty"`  // product_wrong: required (likely file/function)
    Story     string   `json:"story,omitempty"`     // product_wrong/spans_stories: story key(s) when known
    Seed      int64    `json:"seed,omitempty"`      // the seed the failure depends on, when it does
    Issue     string   `json:"issue,omitempty"`     // flaky: required, the tracking issue (#123 or URL)
}
```
Valid only with ctx.CoordinatorRole and outcome completed; unknown verdict refused.

## Store — owner: lead (already being written, internal/store/implement_quarantine.go, implement_nightly_runs.go)

```go
const ImplementQuarantineTTL = 7 * 24 * time.Hour
var ErrQuarantineRefused = errors.New("store: quarantine refused")
type ImplementQuarantine struct {
    ID int64; Parent string; Generation int64; TestID, Issue, Author, Reason string
    TriageAttemptID int64 // graph node attempt id of the triage agent answer; required (>0)
    CreatedAt, ExpiresAt time.Time // ExpiresAt is set by the store: CreatedAt + TTL
}
func (db *DB) QuarantineImplementTest(ctx, q ImplementQuarantine) (ImplementQuarantine, error) // refuses (ErrQuarantineRefused) without issue, author, triage attempt or test id
func (db *DB) ActiveImplementQuarantines(ctx, parent string, now time.Time) ([]ImplementQuarantine, error) // ExpiresAt > now
func (db *DB) ListImplementQuarantines(ctx, parent string) ([]ImplementQuarantine, error)          // all, newest first

type ImplementNightlyFailure struct { TestID string `json:"test_id"`; Seed int64 `json:"seed"`; Status string `json:"status"`; Message string `json:"message,omitempty"` }
type ImplementNightlyRun struct { ID int64; Parent string; Generation int64; Commit string; Seeds []int64; State string /* "clean" | "failed" */; Reason string; Failures []ImplementNightlyFailure; StartedAt, FinishedAt time.Time }
func (db *DB) RecordImplementNightlyRun(ctx, run ImplementNightlyRun) (ImplementNightlyRun, error)
func (db *DB) LatestImplementNightlyRun(ctx, parent string, generation int64) (ImplementNightlyRun, error) // ErrNotFound
func (db *DB) GetImplementNightlyRun(ctx, id int64) (ImplementNightlyRun, error)
```

## Quarantine semantics (agent B, in implement_suite.go)
- Only triage_route (verdict flaky, with issue) calls QuarantineImplementTest, Author "test-manager", TriageAttemptID = the triage answer's attempt.
- A quarantined test still runs. In `suite`, a test with an active quarantine that fails is not a regression; its Note starts with `quarantined until <RFC3339>, issue <issue>`.
- A test whose baseline entry was quarantined counts as tracked (like green) so that after expiry (day 8) its failure is a regression again.
- merge_gate: a regression run whose every regressed test is now actively quarantined opens the gate.

## Nightly (agent C)
- `internal/schedule`: pure func `NightlyDue(last, now time.Time, hour int, loc *time.Location) bool`.
- Defaults in turn: 3 seeds, 02:00 UTC. `nightly_due` due when no nightly run of the generation since the latest nightly slot.
- `nightly_suite` takes the suite lock, runs the full phase once per seed (env LF_TEST_SEED), records ImplementNightlyRun; failures carry their seed. Outcome failed when any test fails/errors in any seed (or a seed cannot run), clean otherwise, retry when lock busy.
- Step output JSON includes `nightly_id`. Graph spec funcs: graphexec.ImplementNightlyDueSpec(), ImplementNightlySpec() in internal/graphexec/implement_nightly.go, added to the list in graphexec/implement.go line ~133. Turn: `func (rt *implementRuntime) nightlySteps() []implementStep` in internal/turn/implement_nightly.go; agent B registers it in implement_steps.go coordinator branch.

## Triage facts (agent B)
The triage agent's handoff note `triage` holds: source ("after_merge" or "nightly"), run id, commit, last green commit, story merged, the failing tests (id, status, rerun status, message), seeds, possibly-flaky tests, active quarantines. test_fix and product_fix receive the triage verdict (reasoning; behaviour, criterion, location) in their handoff note.

## Validate report (agent C)
renderValidateFacts gets two own sections, always present:
- `**Environment and pipeline changes**` — the generation's environment needs (test manager) and the test/state/pipeline files the test engineer saved; "none recorded" otherwise.
- `**Quarantined tests**` — every quarantine of the parent: test, issue, author, expiry, active/expired; "none".
And a `**Test-proved criteria**` flag list: every (Auto) criterion of the approved stories whose TP entries have no passing test in the latest Implement suite run; "every (Auto) criterion has a passing test entry" otherwise.
