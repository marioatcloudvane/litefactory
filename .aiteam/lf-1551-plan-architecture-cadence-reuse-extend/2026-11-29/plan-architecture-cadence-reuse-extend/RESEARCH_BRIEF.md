# Research brief — #1551 Plan architecture cadence (reuse, extend, modify, new)

Status: waiting on four owner answers (q1–q4). Everything else is settled or assumed below.
Evidence commit: `c88501ae7bb3e39a39a358a9e6628b4733115ced` (paths below are at that commit).

## Outcome ledger

### S-01 mode=agent-guidance+operations, size=medium — role/skill text for four roles plus one duplicate-code check per team (five stack profiles); may grow by a small Go change depending on q1/q3 (agent's call)

### O-01 Plan technical stage applies the four-step ladder per central element (owner said: issue body, "Owner decision: the architecture cadence")
Reuse → extend through an existing extension point → modify keeping the contract (one owning story, merges first) → new with a one-line reason. Inheritance only where the codebase already uses it. A contract change prefers "new + planned consolidation" over mode flags.

### O-02 Impact and dependency analysis for every extend/modify element and every new element in a shared path (owner said: issue body, "Owner decision: impact and dependency analysis")
Covers callers/importers (incl. tests, jobs, CLI, scripts), dependent stories and other open work on the same files, data/schema dependents, public interfaces, and test coverage of callers. Records: what may break, how kept compatible, owning story, what must be verified.

### O-03 A short reuse decision table per story, central elements only (owner said: issue body, "Recorded output")
Columns: element, decision (reuse/extend/modify/new), reason, affected callers and dependencies, compatibility, owning story. Where it lives depends on q3.

### O-04 Cross-story collision check: two stories modifying or newly creating the same element is a finding (owner said: issue body, "The plan-set review checks the tables across stories")
Where the check runs depends on q4 (the set stage runs before any table exists).

### O-05 Implementer mirrors the ladder ("search before you write"), follows the table, reports each deviation with its reason in its hand-off (owner said: issue body, "Enforcement 1")
Uses the existing `deviations` list; no new field.

### O-06 Validate review checks the table was honoured and the listed dependents were verified; deviations show in the Validate report (owner said: issue body, "Enforcement 2", "record and show, no invented hard gate")

### O-07 Each team has a duplicate-code check (owner said: issue body, "Each team has a duplicate-code check in CI")
Tool, threshold and blocking behaviour depend on q1 and q2.

### O-08 Uncovered callers found by the impact analysis become test-scope input (owner said: issue body, "become test-scope input for the test manager (#1548)")
Until #1548's test manager exists, they go to the acceptance stage, which already owns tasks and criteria (agent's call).

### O-09 Proof: one Plan run on a multi-story change shows the table filled in, and a collision flagged when two stories touch the same element (owner said: issue body, "Done when"; collision part agent's call)
This is a live owner-run check, not something an agent can prove from tests.

### N-01 No call-graph, import-graph or other new analysis tools for the Plan agent; it uses its existing read and search tools and reading the code (agent's call, settles open decision 3)
Reason: the technical agent is read-only and the five teams span five languages; one tool per language is cost without proven need. Revisit if test runs show missed callers.

### N-02 No test manager / test engineer roles here; that is #1548 (agent's call)

### N-03 No wording tests pinning the new role or skill text (agent's call; matches earlier owner rule recorded in commit 0639d3c2 "the owner excluded wording tests")

### N-04 No clean-up of duplicates that already exist in any repository; the check judges new duplicates only (agent's call)

### K-01 Plan result contract unchanged unless q3 = b: the strict draft decoder refuses unknown fields, and the architecture shape stays `general / data_model / service_design / solution_design` (agent's call)

### K-02 Stage ownership unchanged: technical never writes tasks or criteria; set stage never writes architecture (agent's call)

### K-03 Existing team checks keep running and keep their pass/fail meaning (agent's call)

### K-04 Implement `deviations` format and Validate finding types unchanged; reviewers stay read-only (agent's call)

### K-05 Keep it small: the table lists central elements only; small stories may have one or two rows, a pure wording story none (owner said: "keep it small", "not every function")

## Key findings

1. **No home for a six-column table today (observed).** The typed architecture is four fixed arrays: General (Area | Decision | Rationale), Data Model, Service Design, Solution Design (Element | Collaboration / Contract | Rationale). Unknown fields are refused. Sources: `internal/planbrief/plan_draft.go` (type `PlanArchitecture`, `GeneralDecision`), `teams/source/base-team/plan/skills/plan-evidence/node-result.md` ("Architecture is {general:…}"; "Unknown fields … must fail validation"), `teams/source/base-team/plan/skills/plan-evidence/projection.md` (rendered tables). → q3.
2. **The set stage cannot check tables (observed).** `plan-set` runs once, before the story/technical/acceptance stages, and must not write architecture. Source: `teams/source/base-team/plan/plan.dot` (stage order), `teams/source/base-team/plan/plan-set.md` ("You run before the three per-story Plan stages"; "Never write story drafts, architecture"). There is no post-technical whole-set review step.
3. **Each technical stage already sees sibling stories (observed).** The prompt carries "Retained Plan state", the marshalled `PlanState`, whose `Stories[].Draft` includes each story's architecture. Sources: `internal/turn/plan_graph.go` lines ~666 and ~713; `internal/planbrief/plan_workflow.go` (`PlanState`, `PlanStoryState.Draft`). Inference: a later story's technical stage can compare its table with every earlier story's table. It already has the matching duty for shared places (`plan-technical.md` line 22: name shared places, propose a set revision adding the dependency). → q4 recommendation.
4. **Team checks are hard pass/fail (observed).** A stack-profile check is `name, argv, cwd, env, timeout_seconds, rerun`; there is no advisory flag, and decoding is strict. A failing check is a suite failure in Validate, which starts repair and blocks shipping. Sources: `internal/config/stack_profile.go` (`StackProfile`, `StackCommand`), `internal/config/bug_checks.go` (`BugCheckCommand`), `teams/source/base-team/validate/validate-reporter.md`. Validate reviewers are read-only and cannot run tools (`validate-code.md`, `validate-architecture.md` Role). → a "finding only" duplicate check needs a small Go change (q1).
5. **Current checks per team (observed, `teams/source/*/stack-profile.json`):** Go: `make check` (target repo's own Makefile); Python/FastAPI: format, lint, types, tests + frontend typecheck/lint/test/build (Python + Node available); Next.js: `npm run lint`, `npm run build`; .NET: restore, build, format, test (no Node required); Swift: simulator build and test (no Node required).
6. **This repository's own lint (observed).** `.golangci.yml` uses the `standard` set plus extras; `dupl` is not enabled. `make check` fails on any finding. GitHub CI (`.github/workflows/check.yml`) runs `make check` on main, reports only. Existing duplicate count: not measured (Research runs no builds or linters) — unknown.
7. **Existing text to extend (observed).** `plan-technical.md` lines 20–21 and 45 ("what the story reuses and what it must not duplicate"); `plan-technical-shaping/SKILL.md` line 18 ("inheritance only where relevant"); `story-worker.md` line 66 (deviations for gaps); `implement-result/SKILL.md` (Ruling line format); `validate-architecture.md` line 19 (follows the approved design).
8. **No release regeneration needed (observed).** Generated team releases and `cmd/teamrelease` were deleted in commit b5eb77e1; teams install from `teams/source`.

## Impact analysis

- **Touched:** `teams/source/base-team/plan/plan-technical.md`, `plan/skills/plan-technical-shaping/SKILL.md`, possibly `plan/skills/plan-acceptance-shaping/SKILL.md` (O-08); `implement/story-worker.md` and/or `implement/skills/implement-result/SKILL.md`; `validate/validate-architecture.md` (or `validate-code.md`) and `validate/skills/validate-review`; five `stack-profile.json` files; possibly `.golangci.yml`. If q1=a: `internal/config/stack_profile.go` plus the Validate suite/report path. If q3=b: `internal/planbrief/plan_draft.go`, projection rendering, node-result docs and examples.
- **Depends on it:** every Plan technical run, every Implement story worker, every Validate run, on all five teams. Installed teams pick up new text on reinstall from source.
- **Superseded:** the vague "what it reuses / must not duplicate" lines are replaced by the ladder; nothing else is retired.
- **Data and compatibility:** existing plan drafts must still decode (K-01). A new check on target repos needs its tool present on the host or fetchable; network/sandbox reachability of `npx`/`go run` inside checks is unverified — Plan must settle it.

## Open questions (asked)

- q1 business — duplicate check: finding only or blocking?
- q2 technical — tool per team.
- q3 technical — where the reuse table lives.
- q4 technical — where the cross-story collision check runs.

## Assumptions

- Duplicate check looks at changed files against the base, not the whole repository (N-04).
- Threshold starts conservative (roughly 10+ duplicated lines) so false alarms stay rare; Plan picks exact numbers per tool.
- The proof run (O-09) is performed by the owner on a real multi-story issue after delivery.
