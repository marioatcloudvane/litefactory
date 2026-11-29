# Test-environment service — interface sketch (design input, not final)

Source: issue #1548 "Environment service interface (sketch)", refined by Research. Plan may change names; the behaviour is the scope.

## Calls

| Call | Input | Output | Notes |
|---|---|---|---|
| `request(state)` | state name (`fresh`, `initialized`, …), optional `isolation=per_test` | descriptor | Served from the warm pool; health-checked before hand-out. |
| `release(id, dirty)` | descriptor id, whether it was written to | — | Dirty copies are dropped and recreated, never reused. |
| `build(state)` | state name | template name `<state>-<hash>` | Factory-only, deterministic. Runs the test engineer's seed code. |
| `gc()` | — | removed templates/copies | Old hashes, leaked copies, disk bound. |

## Descriptor (JSON or env vars)

| Field | Env var | Meaning |
|---|---|---|
| `id` | `LF_TESTENV_ID` | Copy identity, for `release`. |
| `state` | `LF_TESTENV_STATE` | Named state. |
| `hash` | `LF_TESTENV_HASH` | Hash of migrations + seed code + auth config (+ any declared input). |
| `dsn` | `TEST_DATABASE_URL` | Database copy DSN. Reuses the name the story worker already honours. |
| `app_url` | `TEST_BASE_URL` | When an app is started for the copy. Reuses the existing name. |
| `tokens` | `LF_TESTENV_TOKEN_<ROLE>` | Test-only credentials by reference (owner, worker). Never real secrets; never in reports. |

## Template hash inputs

Migrations directory, seed/state code, auth config, plus any path the state definition declares. A missing input = stale pool (known pitfall), so the state file must list its inputs and the factory refuses a state without them.

## Health checks before hand-out

Migrations at head; admin present (for states that promise one); worker credentials valid; workers start; one auth smoke request succeeds. Failure → rebuild once → still failing → report to the test engineer as a template repair (never product code).

## Triggers

Hash change; story merge into the feature branch; nightly random-order run (several seeds); failed health check (rebuild once, then report).

## Postgres mechanics

`CREATE DATABASE copy TEMPLATE tpl` after terminating connections to `tpl`; data cleaned between tests (truncate), copy per test only on opt-in; no per-test transactional rollback except declared pure DB-unit tests. Reference pattern: IntegreSQL.
