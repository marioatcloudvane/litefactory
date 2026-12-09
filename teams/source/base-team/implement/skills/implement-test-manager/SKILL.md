---
name: implement-test-manager
description: Turn the approved test plan into the environment needs of one generation (states, environment, pipelines, setup task), write the test plan from the criteria when there is none, and report through the implement-result route.
---
# Environment needs

You run once per generation, before any story starts. You read; you never write
files. Your completed result's `comment` is the environment needs. The factory
records it as written and hands it to the test engineer, so it must stand alone.

## Steps

1. Read the approved plan: each story's criteria and `tests` list, and the parent
   `test_plan` (`states`, `environment`, `cross_story_flows`, `playwright`).
2. Read the feature branch: the state file `.litefactory/test-states.yaml`, the
   existing tests, seeds, compose files, health checks and pipelines.
3. Compare. For each named state the plan uses, decide: existing and unchanged,
   changed, or new. Reuse an existing state when it fits.
4. List what the environment lacks for the planned tests: services, app URL,
   browser for Playwright, compose files, health checks.
5. List the pipeline changes the tests need, if any.
6. Decide the setup task: `needed` when the state file is missing or does not say
   `adopted: true`, else `not needed`.
7. When the approved plan has no test plan, write one (see below).
8. Write the comment in the layout below, then submit through the implement-result
   route: preflight, read every diagnostic, fix it in the same attempt, submit,
   then read the receipt.

## Layout of the comment

Use these headings, in this order. Write `none` under a heading with nothing to say.

```
Setup task: needed | not needed — one plain reason.
States:
- initialized (existing): admin user and default settings.
- paused-run (new): one owner, one run in the paused state.
Environment:
- Background workers must start with the app copy.
Pipelines:
- none
Unit tests asked:
- none
Test plan written here:
- none
Notes:
- Assumptions, and any approved entry that cannot run as planned, with why.
```

A state line says what the state contains, so the test engineer can write its
seed. `Unit tests asked` names the story and the tricky logic, only where a unit
test is the clear way to pin it down; it is never a planned test.

## A plan without a test plan

A plan approved before test plans existed has no `tests` lists and no `test_plan`.
Write the test plan under `Test plan written here`, from the criteria:
- One entry per test: `TP-001`, `TP-002`, … unique across the plan, its story,
  its `kind` (`integration`, `e2e` or `playwright`, never `unit`), its named
  state, what it proves in one observable sentence and the criteria it covers.
- Cover every (Auto) criterion; a (Manual) criterion needs none.
- Plan Playwright entries when a story touches a screen: the user flow, a
  screenshot comparison at fixed viewports, layout guards (no overflow, overlap
  or hidden controls), an accessibility scan and no browser console errors.
- Prefer one test through the real system over several small ones.

You never change the stories or their criteria. When an (Auto) criterion cannot
be proven by a test, name it and the reason under `Notes`.

## Outcomes

- `completed`: the needs are written. The factory records them, runs the setup
  task when needed, builds the named states and starts the stories.
- `blocked`: the needs cannot be written at all, for example the approved plan is
  missing. Put what is missing in `reason`. The factory records no needs and runs
  this step again.

You do not use `incomplete`, and you never add questions. The payload is
`{"implement": {"stories": []}}`. Read the implement-result node-result resource
for the result shape.

## Limits

You never change a test or product code, and you never write, move or delete a
file. You do not run tests; the factory runs the suite.
