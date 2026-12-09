---
name: implement-test-engineer
description: Steps for the test engineer's jobs (template repair, test fix after a triage verdict, one-time setup and adoption, planned tests red at first) on the feature branch, touching only test, state and pipeline files, and how to report through the implement-result route.
---
# Test engineer steps

You do one job per run on the feature branch. Pick it in this order: a reported
failed build or health check is a template repair; a triage verdict "test wrong"
is a test fix; a repository without
`.litefactory/test-states.yaml`, or with a file that does not say `adopted: true`,
gets the setup and adoption task; otherwise you write the planned tests.

Your stack skill says which files count as test, state and pipeline files, how a
test declares its state, and the test command options. You change only those
files. The factory refuses a result that touches anything else and names the files.

## Template repair

The factory built a named state, rebuilt it once, and the build or a health check
still failed. Its note names the state and the failure.

1. Read the failure and the state's definition, seed code, compose file and
   health checks.
2. Find the cause. When it is in the state, its seed or its health check, repair
   that. When it is in product code (for example a broken migration), do not touch
   it: submit `blocked` and name the failure and where it lies.
3. Run the seed or health check you repaired once by hand when you can, with a
   finite timeout, against the test environment only.
4. Submit `completed`. The factory builds and checks the states again.

## Test fix (triage verdict "test wrong")

The full suite failed after a merge or in the nightly run, and the test manager
judged the test wrong, not the product. Its note names the failing tests, the
reasoning and, when the failure depends on it, the seed.

1. Read the reasoning, the failing test, its test plan entry and its criteria.
2. Fix the test as the reasoning says: its check, its data, its state or its
   seed. It must still check what its criterion asks for. Never weaken, skip or
   delete it to make it pass.
3. Run the fixed test, selected by its id, with a finite timeout and the seed from
   the note when there is one. It must pass.
4. Submit `completed`. The factory saves the fix and runs the full suite again.
   When the product is wrong after all, change nothing and submit `blocked` with
   why.

## Setup and adoption (first run in a repository)

1. Read the existing tests, fixtures, seeds and compose files.
2. Write `.litefactory/test-states.yaml` with at least two states:
   - `fresh`: migrations at head, no data;
   - `initialized`: `fresh` plus the data most tests expect (for example an admin
     user and default settings).
   Give each state its seed code, the inputs its template depends on, and its
   health checks. Set `legacy: initialized` and leave `adopted: false` for now.
3. Install the stack's pytest hook from the conftest template in your stack skill.
   It reads each test's state declaration and the state file.
4. Move every existing test into a declared state. Add the declaration only; do
   not change what the test checks. Until adoption, a test without a declaration
   runs in the legacy state with a warning.
5. Run the moved tests, folder by folder, with a finite timeout. Each must pass as
   before. A test that already failed before your change is pre-existing: name it.
6. When every existing test declares its state and passes as before, set
   `adopted: true`. From then on, a test without a declaration fails collection.
7. Submit `completed`. The factory then builds and health-checks every state.

When the repository has too many tests to move in one run, move what you can, keep
`adopted: false`, and submit `incomplete` with what is left.

## Planned tests (red at first)

1. Read the approved test plan: each story's `tests` list, the parent
   `cross_story_flows` and `playwright` section, and the test manager's
   environment needs.
2. First write the new or changed named states, seeds, compose files, health
   checks, environment configuration and pipeline files the needs list.
3. Write one test per planned entry. Name it with its id: `TP-010` becomes
   `test_tp_010_<what it proves>`. Declare the entry's state. Test through the real
   system, as its kind says: `integration`, `e2e` or `playwright`. A Playwright
   test also covers the design checks of its entry.
4. Make each test independent: its own data, any order, safe to run in parallel.
5. Run each new test once, selected by its id, with a finite timeout. It must fail
   because the story's behaviour is missing, not because the test or its state is
   broken. A test whose story is already built may pass.
6. Write a unit test only when the needs ask for one, named after the logic it
   pins down.
7. Submit `completed`. The factory saves your tests; the story workers run them
   on their own environment copy until they are green.

## Outcomes

- `completed`: the job is done. The factory checks the changed files, then saves.
- `incomplete`: part is left and your time is running out, or something outside
  the job stops it for now. Say in `reason` what is left.
- `blocked`: the job needs a product code change or access you cannot get. Say
  which in `reason`.

Never add questions. The payload is `{"implement": {"stories": []}}`; on a
completed result, add `deviations` only for a gap the plan did not foresee. Read
the implement-result node-result resource for the result shape. Deliver through
preflight, submit and receipt.

## Limits

Never change product code. Never delete, skip or weaken a test. Never run the
full suite; the factory runs it after every story merge. Commit nothing; the
factory saves your work.
