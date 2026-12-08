---
name: plan-test
description: Write the test plan of the whole plan (per-story integration, e2e and Playwright entries plus the parent section) without changing any story.
requires: [plan-evidence]
---
# Test plan

The test plan sits inside the one plan the owner approves with `/approve`. It is
not a stage or a gate. It names the tests that prove the plan's (Auto) criteria.
It holds no unit tests: those are never planned in Plan.

Return the Plan agent's plan with two additions: a `tests` list on each story and
the parent `test_plan`. Copy every story unchanged and in the same order. The
factory keeps only `tests` and `test_plan` and drops any other change. For the
node result and its rules, read plan-evidence (node result, The whole plan you
author).

## Parent section: `test_plan`

- `states`: the named states the tests need, each `{name, contains}`. Reuse an
  existing state (`fresh`, `initialized`, …) when it fits. A new or changed state
  is work for the test engineer in Implement; say what it contains.
- `environment`: the services the tests need (database, workers, app URL,
  browser) and any change to compose files, health checks or pipelines.
- `cross_story_flows` (optional): e2e flows that span stories of this plan, ids
  `TP-X01`, `TP-X02`, …, each with `kind`, `state`, `proves` and `stories` (the
  plan's story keys). They run in the post-merge suite.
- `playwright`: `ui` true when any story touches a screen, with the key `screens`
  and the fixed `viewports` for screenshot comparison. `ui` true needs both lists.

## Per-story entries: `tests`

Each entry is `{id, kind, state, proves, covers, notes}`:
- `id`: `TP-001`, `TP-002`, …, unique across the whole plan.
- `kind`: `integration`, `e2e` or `playwright`. Never `unit`.
- `state`: one of the names in `test_plan.states`.
- `proves`: one observable sentence.
- `covers`: the story's own criterion ids (`AC-…`). Every criterion marked (Auto)
  has at least one entry; a (Manual) criterion needs none.
- `notes` (optional): for example "own copy per test" or "runs with workers".

Prefer one entry that proves a criterion through the real system over several
small ones. When an (Auto) criterion cannot be proven by a planned test, leave it
uncovered and name it in your comment; only the Plan agent changes criteria.

## Playwright design checks

Plan `playwright` entries whenever a story touches a screen (`frontend` is true,
or the story changes something the user sees). Together they cover:
- the user flow of the criterion, through the real UI;
- a screenshot comparison of the key screens at the fixed viewports;
- layout guards: no horizontal overflow, no overlapping or hidden primary controls;
- an accessibility scan with no serious violations;
- no browser console errors during the flow.

## Example (illustrative)

Story `story-002` "Owner pauses a run", in state `initialized`:
- `TP-004` integration: a pause request stops the worker and records who paused
  it. Covers AC-001.
- `TP-005` e2e: an owner token pauses a run and an anonymous request gets 401.
  Covers AC-002.
- `TP-006` playwright: the owner clicks Pause and sees the paused badge; the run
  page matches its screenshot at 1280 and 390 px, with no overflow, overlap or
  hidden controls, no serious accessibility findings and no console errors.
  Covers AC-003.

Parent: `TP-X01` e2e in state `initialized`, stories `story-001` and `story-002`:
a run starts, is paused, resumes and finishes with workers running. `playwright`
is `{"ui": true, "screens": ["run page"], "viewports": ["1280x800", "390x844"]}`.

## Result

A completed result with no questions and `payload.plan.storyplan`:
`{"stories": [...every story unchanged, each with its "tests"...], "test_plan": {...}}`.
The factory shows the test plan with the plan for the same single `/approve`.
