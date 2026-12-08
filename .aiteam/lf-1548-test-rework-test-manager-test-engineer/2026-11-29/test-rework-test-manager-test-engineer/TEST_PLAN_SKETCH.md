# Plan test plan — sketch

Written by the test manager inside Plan, right after the plan agent drafts the stories. It is published with the plan and approved by the same single `/approve`. It contains no unit tests.

## Parent section (once per plan)

| Field | Meaning |
|---|---|
| `states` | Named states the plan needs: existing (`fresh`, `initialized`) or new/changed ones, each with what it contains. A new or changed state is test-engineer work. |
| `environment` | Services the tests need: database, background workers, app URL, browser. Also any change to compose, health checks or pipelines. |
| `cross_story_flows` | End-to-end flows that span stories (for example "auth startup, then a worker sends mail, then the ledger books it"). They run in the post-merge suite and catch what MAR-139 missed. |
| `playwright` | Whether the plan touches a UI (yes/no), plus the key screens and viewports for screenshot comparison. |

## Per-story entries

| Field | Meaning |
|---|---|
| `id` | `TP-001`, `TP-002`, … |
| `kind` | `integration`, `e2e` or `playwright`. Never `unit`. |
| `state` | The named state the test declares. |
| `proves` | One observable sentence. |
| `covers` | `AC-…` ids. Every (Auto) criterion is covered by at least one entry. |
| `notes` | Optional, e.g. "own copy per test" or "runs with workers". |

## Playwright design checks (when the story touches a UI)

- The user flow of the criterion, through the real UI.
- A screenshot comparison of the key screens at fixed viewports (desktop, mobile).
- Layout guards: no horizontal overflow, no overlapping or hidden primary controls.
- An accessibility scan (axe) with no serious violations.
- No browser console errors during the flow.

## Example (illustrative)

Story-002 "Owner pauses a run":

- `TP-004` integration, state `initialized`: a pause request stops the worker and records who paused it. Covers AC-001.
- `TP-005` e2e, state `initialized`: an owner token pauses a run and an anonymous request gets 401. Covers AC-002.
- `TP-006` playwright, state `initialized`: the owner clicks Pause and sees the paused badge; the run page matches its screenshot at 1280 and 390 px; no console errors. Covers AC-003.

Parent cross-story flow: `TP-X01` e2e, state `initialized`: a run starts, is paused, resumes and finishes with workers running.

## Who uses it

- **Implement start:** the test manager derives the environment needs. The test engineer writes the entries as red tests.
- **Story workers:** see the entries for their story and turn them green.
- **Post-merge suite:** runs all entries plus the cross-story flows.
- **Validate:** the acceptance reviewer checks that every (Auto) criterion has a passing entry.
