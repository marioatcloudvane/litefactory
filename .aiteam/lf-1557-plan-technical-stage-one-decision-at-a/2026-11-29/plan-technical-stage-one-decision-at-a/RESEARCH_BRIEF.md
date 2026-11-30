# Research brief — #1557 Plan technical stage: one decision at a time

Status: waiting on two owner answers (q1, q2). Everything else is settled or assumed below.
Evidence commit: `c88501ae7bb3e39a39a358a9e6628b4733115ced` (paths below are at that commit).

## Outcome ledger

### S-01 mode=agent-guidance+change, size=small — Markdown in the Plan technical role and its shaping skill; no graph change; Go only if q2 = b (agent's call)

### O-01 The technical architect builds the full decision list on its first run, one row per central element, each row proposed, owner-settled or default (owner said: issue #1557, "Target design" 1)
Rows follow the #1551 ladder (reuse → extend → modify keeping the contract → new) plus impact and dependency notes.

### O-02 Each ask posts exactly one item — the row whose answer changes the most other rows; ties go to the row with the most affected callers or dependent stories — with options, a recommendation and one line saying how many items remain (owner said: issue #1557, "Target design" 2)

### O-03 After each owner answer the architect records it as owner-settled, drops rows the answer made moot, re-ranks, and posts the next item (owner said: issue #1557, "Target design" 3)

### O-04 Plain-reuse rows with no contract change are never asked; they are listed as "defaults — veto by naming one" (owner said: issue #1557, "Target design" 4)

### O-05 Stop rule: when no remaining row would change another, the architect returns `done` with the assembled stage; the owner approves it once with the existing `/approve-plan` (owner said: issue #1557, "Target design" 5)

### O-06 `proceed` (or "yes to all remaining") accepts the recommendation for every remaining row; the architect returns `done` in that same run (agent's call — settles open decision 3; matches #1556 O-05)

### O-07 Applies to every story size; a story with no row that changes another goes straight to `done` with no question, so small stories cost nothing extra (agent's call — settles open decision 4)

### O-08 Cap on questions per story — pending q1

### O-09 Where the decision list lives and how the owner sees it — pending q2

### O-10 Proof: a test Plan run shows one item per technical ask, re-ranking after each answer, a defaults list for veto, and one assembled stage approved once (owner said: issue #1557, "Done when")

### N-01 No graph (DOT) change: the ask → wait → rerun loop already exists (owner said: issue #1557, "No graph change")

### N-02 Individual answers are not binding in the factory sense; only the final stage approval is. No new approval state in Go (agent's call — settles open decision 1, following the issue's recommendation)

### N-03 No interim drafts: questions go only through `ask`, so no candidate is created before the end (owner said: issue #1557, "Do not post interim drafts")

### N-04 The set, story and acceptance stages keep their current behaviour; acceptance one-at-a-time is #1555, Research is #1556 (agent's call)

### N-05 The shared run-rules skill is not edited; the technical role overrides "Batch all questions into one result" through the existing "the role wins" clause (agent's call; same route as #1556 N-05)

### N-06 No fix for #1535 here; an answer that contradicts approved story text is flagged at once, as today (owner said: issue #1557, "That path still depends on #1535")

### N-07 No wording tests pinning the new text (agent's call; owner rule recorded in commit 0639d3c2)

### K-01 Plan result contract unchanged: `ask` = incomplete, a reason, ≥1 question, no story request; `done` = completed, no questions, exactly one story request (agent's call)

### K-02 Approval stays one per stage, bound to one candidate and revision; open draft questions still block it (agent's call)

### K-03 Stage ownership unchanged: technical never writes tasks or criteria (agent's call)

### K-04 Already-settled owner answers are never re-asked (agent's call; existing rule, plan-technical.md line 32)

## Key findings

1. **The issue's reading of today is correct (observed).** `teams/source/base-team/plan/plan-technical.md` line 32 "Ask everything in one response", line 83 "always provide all options", line 93 an ask carries no story request; `teams/source/base-team/shared/skills/run-rules/SKILL.md` "Batch all questions into one result" (note: path is `base-team/shared/…`, not `shared/…` as the issue says); `teams/source/base-team/plan/plan.dot` technical_* nodes: ask → `waiting`, draft → review → `waiting`.
2. **Any non-approve reply reruns the stage (observed).** `internal/planbrief/plan_workflow.go` ~line 525–545: a reply whose first word is not `/approve-plan` or `/retire-plan` is consumed and the wait cleared. Approval checks refuse open draft questions (`approvalChecks`, ~line 563). `StageRevision` drops questions from the hash (~line 94).
3. **The rerun sees the previous result (observed).** `internal/turn/plan_graph.go` ~line 696–706 and `internal/turn/plan_graph_result.go` `untrustedPlanContext`: the predecessor attempt's full retained result (comment, questions, artifacts) is put into the next prompt. Inference: only the latest prior result is replayed, so the decision list must be re-carried in full on each ask (in the comment/questions, or in a file).
4. **Plan can write a file but cannot link it (observed).** Plan story runs get a session directory (`plan_graph.go` ~line 689, `sessionDirectoryContext` in `research_workflow.go` ~line 470). The shared graph run commits worktree changes on success (`harvest.go` `save`, called from `research_workflow.go` ~line 382; inference that Plan graph runs take this path). But `PlanWorkflowPolicy` (`plan_graph.go` line 30) has no `Artifacts` validator or link rendering, unlike Research (`workflow_policy.go` ~line 157). Plan's question comment is the agent's comment plus a plain list of questions and options (`plan_graph.go` `comment`, `planQuestionLines` ~line 963) — no "Saved documents" list and no factory "Next" line. → q2.
5. **No pass cap problem (observed).** The step budget (`internal/graphexec/graphexec.go` `DefaultStepBudget = 200`) resets on every accepted owner reply, so a long one-item dialogue never runs out of passes.
6. **Related work is all still in Research (observed: branches `origin/lf/1551-…`, `1554-…`, `1555-…`, `1556-…`, `1535-…` each hold one Research commit).** #1551 asks (its q3) where the reuse table lives in the typed draft — today the architecture is four fixed arrays and unknown fields are refused. This issue's final assembled stage uses whatever #1551 decides; the one-at-a-time flow itself does not depend on that answer.

## Before → after

| Point | Before | After |
| --- | --- | --- |
| Questions per ask | all at once | one, the most consequential |
| Options | all options, all decisions | one item's options + recommendation + "N remaining" |
| Defaults | mixed into the draft | listed for veto, never asked |
| Draft | posted after one round | posted once, at the end |
| Approval | `/approve-plan` once per round of corrections | `/approve-plan` once |
| Shortcut | none | `proceed` accepts all remaining recommendations |

```mermaid
flowchart LR
  A["First run: build decision list"] --> B{"Any row changes another?"}
  B -->|"yes"| C["Ask the top row"]
  C --> D["Owner answers"]
  D --> E["Record, drop moot rows, re-rank"]
  E --> B
  B -->|"no, or proceed"| F["done: assembled stage"]
  F --> G["/approve-plan once"]
```

## Impact analysis

- **Touched:** `teams/source/base-team/plan/plan-technical.md` (lines 19–25, 32, 45–51, 83), `teams/source/base-team/plan/skills/plan-technical-shaping/SKILL.md` (ranking rule, decision list, defaults, stop rule). If q2 = b: `internal/turn/plan_graph.go` (`PlanWorkflowPolicy`, `comment`) to validate and link a declared Plan artifact, plus `plan-evidence/node-result.md`.
- **Depends on it:** every Plan technical run on every team (all teams install from `teams/source`; no release regeneration, commit b5eb77e1). Owners who reply to technical questions.
- **Superseded:** the "ask everything / all options" rule for this stage only.
- **Data and compatibility:** no state or schema change; in-flight technical stages keep working — the next rerun simply follows the new text. Shared files with #1551 and #1554 (both edit `plan-technical.md` and the shaping skill) → merge order matters.

## Decisions settled without asking (from the issue's open decisions)

- Open decision 1 → N-02 (one final approval).
- Open decision 3 → O-06 (`proceed` ends the sequence).
- Open decision 4 → O-07 (all sizes; zero-question stories go straight to done).
- Open decision 5 → assumption A1 below.

## Assumptions

- A1 (agent's call): Plan orders this work after #1551 lands (it works through #1551's ladder and edits the same two files) and after #1554 if that lands first, to avoid text conflicts. If #1551 is still open when this is built, the decision list uses the ladder words defined here and adopts #1551's table later.
- A2 (agent's call): "Central element" means the same as in #1551 — a component, interface or data shape the story reuses, changes or creates; not every function.
- A3 (agent's call): Proof (O-10) is run by the owner on a real multi-decision story after delivery.

## Open questions (asked)

- q1 business — cap on questions per story.
- q2 technical — where the decision list lives and how the owner sees it.
