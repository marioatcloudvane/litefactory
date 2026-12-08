# Research brief — #1548 Test rework: test manager, test engineer, code-only implementers, Plan test plan, factory test-environment service

Status: scope settled. The owner answered q1–q4 with "a" and added a test plan in Plan; q5 "s" is read as "a" (see A-05). This is a design scope; it is built as separate stories together with #1547.

Reference material:
- [ENV_SERVICE_INTERFACE.md](ENV_SERVICE_INTERFACE.md): calls, descriptor, hash inputs, health checks, triggers.
- [TEST_PLAN_SKETCH.md](TEST_PLAN_SKETCH.md): what the Plan test plan holds, with an example.

## Outcome ledger

### S-01 mode=feature+agent-guidance+operations, size=large — new roles and graph nodes, a Plan test plan, a new factory service and a changed implementer contract; independent parts must be split into stories (agent's call)

### O-01 Three separate roles exist: test manager, test engineer and implementation engineer, each with the "does / never does" limits of owner decision 4 (owner said: issue #1548 decision 4)

### O-02 The test manager acts at two points with no new owner gate: in Plan it writes the test plan, and as the first step of the Implement coordinator, before any story starts, it turns the approved test plan into environment needs and hands them to the factory (owner said: q5 read as "a" (A-05), plus "the plan phase should now add a test plan")

### O-03 The test engineer writes integration, end-to-end and Playwright tests from the approved test plan, in parallel with Implement; the tests start red and implementers make them green (owner said: decision 5, A-06)

### O-04 Story workers write product code only. They run the test engineer's tests on their own environment copy until green and never write or change tests (owner said: decision 4, A-03)

### O-05 The whole suite runs on the feature branch after every story merge. Only a regression stops further merges, meaning a test that was green turns red; tests still red because their story is unbuilt block nothing (owner said: A-02)

### O-06 The test manager triages every failure and never edits a test. A wrong test goes to the test engineer with the reasoning. A product fault goes to the implementation engineer with the behaviour, the criterion and the likely location. A failure spanning stories goes to the #1546 integration repair step (owner said: decision 6)

### O-07 The factory provides a test-environment service for every installation and repository: template databases built from named-state seeds, health-checked copies via `request(state)` / `release(id, dirty)`, a warm pool, garbage collection with a disk bound, and rebuilds on the listed triggers (owner said: decision 1 and the interface sketch)

### O-08 The test engineer writes and maintains named-state definitions, seed code, compose files, health checks and per-repository environment configuration. On a failed build or health check it repairs the template, never product code (owner said: decision 2)

### O-09 Named states are code in the app repository. Every test declares its state, and after adoption (O-14) a test without a declaration fails collection (owner proposed default; A-04)

### O-10 A template is identified by a hash of migrations, seed code, auth config and any input the state declares; a hash change forces a rebuild (owner proposed default)

### O-11 Tests run in random order and in parallel, and a nightly run uses several random seeds (owner proposed default)

### O-12 Only the test manager may quarantine a flaky test, always with an issue and a 7-day expiry, and the quarantine list appears in every Validate report (owner proposed default)

### O-13 The test manager's environment and pipeline changes land on the feature branch and appear as their own section in the Validate report (owner said: decision 3)

### O-14 Existing repositories migrate through a one-time adoption task by the test engineer on the first run in a repository. Until it finishes, undeclared tests run in a default `legacy` state with a warning; after it, the hard rule of O-09 applies (owner said: A-04)

### O-15 The owner approves the design before implementation stories start (owner said: "Done when")

### O-16 Plan adds a test plan to the one plan the owner approves with `/approve`. It is a parent section (named states, environment needs, cross-story flows) plus per-story test entries, each naming its kind (integration, e2e or Playwright), named state, what it proves and the criteria it covers. It lists no unit tests (owner said: "the plan phase should now add a test plan … should of course not write unit tests but integration and e2e testing and also playright tests")

### O-17 Playwright tests are planned whenever a story touches a user interface. Besides the user flow, they catch design errors: screenshot comparison of key screens at fixed viewports, layout breakage (overflow, overlap, hidden controls), an accessibility scan and browser console errors. They use the same environment pool and descriptor as the integration tests (owner said: "playright tests if applicable to catch design errors and alike"; check list is agent's call)

### O-18 The test plan, not the story worker, now proves the machine-checkable criteria. The "at most one (Auto) criterion per story" rule gives way: every criterion that a planned test proves is (Auto) and names its test-plan entries; the rest stay (Manual) (agent's call; follows from O-16)

### O-19 Unit tests are never planned in Plan. The test engineer writes one only when the test manager asks for it during Implement or triage, to pin down tricky logic or a hard-to-locate failure (owner said: A-03, narrowed by the later O-16 comment; later wins)

### N-01 CI/CD pipelines and per-task environment provisioning themselves: covered by #1547, which this issue consumes (owner said: issue context)

### N-02 Validate-to-Implement repair routing, execution authority and evidence handoff: covered by #1546; triage only hands "spans stories" failures to it (owner said: issue context)

### N-03 Schemathesis API contract tests: phase 2, after named states exist (owner proposed default)

### N-04 pytest-testmon impact selection as a gate: it gives fast feedback inside a story only, and the post-merge gate is always the full suite (owner proposed default)

### N-05 Writing code, stories or the implementation plan in this Research (agent's call)

### N-06 Coding agents changing shared seeds ad hoc: a new or changed state is test-engineer code that goes through review (owner said: interface sketch)

### N-07 Environment backends other than Postgres template databases in the first delivery; other database types come later as their own stories (owner said: A-01)

### N-08 Unit tests in the Plan test plan (owner said: "should of course not write unit tests")

### N-09 A separate owner approval for the test plan: it rides on the existing single `/approve` of the whole plan (owner said: decision 3 "no extra owner approval step")

### K-01 Validate keeps its one full-suite run on one exact commit, its three read-only reviewers and its owner delivery commands; the post-merge suite adds to it and does not replace it (agent's call)

### K-02 Validate repair keeps its limits, including "no deleted or skipped test" and "no changed acceptance criterion" (agent's call; source: validate.dot `repair_check` `lf_forbid`)

### K-03 Graph files stay the only place the flow lives; Go supplies steps and never picks the next step (agent's call; source: implement.dot and plan.dot headers)

### K-04 Plan stays one plan with one `/approve`, and the AC-nnn criterion format stays. The test plan is added inside it, not as a stage or gate (owner said: decision 3; source: plan.dot header at d6ca4406)

### K-05 Repositories and frozen team releases without named states keep working until adopted (O-14) (owner said: A-04)

### K-06 Agents never run the repository's full check themselves; the factory runs the suite (agent's call; source: commit 39b50d1d)

### K-07 Parents still on the earlier staged Plan flow (set, story, technical, acceptance) keep working. Their test plan, if any, is added in the acceptance stage under the same gate (agent's call; source: plan.dot lines 7–9)

### A-01 q1 "What does the first delivery of the environment service cover?" — owner: "q1: a"

### A-02 q2 "When the suite fails after a story merge, what does it stop?" — owner: "q2: a"

### A-03 q3 "Implementers write no tests, so who writes unit tests?" — owner: "q3: a"

### A-04 q4 "How do existing repositories move their old tests into named states?" — owner: "q4: a"

### A-05 q5 "Where does the test manager sit in the workflow?" — owner: "q5: s". "s" is not an offered option. It is read as "a" (the key next to it, and the recommended option), combined with the owner's added Plan test plan as in O-02 (agent's call; the owner may correct)

### A-06 Added instruction — owner: "also, the plan phase should now add a test plan; this also needs to be sketched out; the test plan should of course not write unit tests but integration and e2e testing and also playright tests if applicable to catch design errors and alike!"

## Target flow

```mermaid
flowchart LR
  P["Plan agent: stories + criteria"] --> TP["Test manager: test plan"]
  TP --> AP["Owner: one /approve"]
  AP --> TM["Implement start: test manager env needs"]
  TM --> ENV["Factory: build templates"]
  ENV --> TE["Test engineer: red tests"]
  ENV --> SW["Story workers: code only"]
  SW --> M["Merge + full suite"]
  M -->|"regression"| TR["Test manager triage"]
  M -->|"no regression"| V["Validate"]
```

- **Plan:** `plan_agent` drafts the stories as today. A new `plan_test` node then runs the test manager role on the draft and adds the test plan. `plan_review` publishes both, and the one `/approve` covers both. When the owner replies with changes, both nodes run again. (agent's call)
- **Implement coordinator:** after `sync_start`, a `test_prepare` node runs the test manager. It reads the approved test plan and writes the environment needs: new or changed states, environment changes and pipeline changes. A factory `env_prepare` step then builds and health-checks the templates. `ready` starts the story workers and one test-engineer job at the same time. After each `merge`, a factory `suite_after_merge` step runs; a regression goes to a `triage` node, which runs the test manager and routes the failure as O-06 describes. (agent's call)
- **Models:** the test manager runs on the flagship tier: in Plan about the same budget as the plan agent, and per triage about 15 minutes. The test engineer runs on the balanced tier with write access limited to test, state and pipeline files. The test-environment agent of #1547 and the test engineer are one role. (agent's call)

## Key findings

Observed at c88501ae, rechecked at d6ca4406.

1. **The story worker writes its own tests and is the only tester before Validate.** Its role says the factory merges a story without running any test. Source: `teams/source/base-team/implement/story-worker.md`, lines 5, 19 and 24. (observed)
2. **The Implement graph has no test step between merges.** Coordinator path: `sync_start → merge → ready → await → handoff`. Source: `teams/source/base-team/implement/implement.dot`. (observed)
3. **Plan now writes one whole plan that the owner approves once with `/approve`.** The `plan_agent` node is followed by `plan_draft` and `plan_review`, and the old four stages remain only for older parents. The test plan therefore belongs in this one plan, not in a separate stage. Sources: `teams/source/base-team/plan/plan.dot` lines 1–9 and 38–45; `plan/plan.md`; `plan/skills/plan-whole/SKILL.md` (commit 6219b25c). (observed)
4. **The plan result has a typed story draft** (user story, scope, architecture, criteria, tasks) that the validator checks strictly: "Unknown fields … must fail validation". A test plan needs a schema extension and validator support; free text in an existing field is not enough. Source: `plan/skills/plan-evidence/node-result.md`. (observed; the schema change is an inference)
5. **The criteria rules allow at most one (Auto) criterion per story.** That conflicts with a test plan that proves many criteria by test, hence O-18. Source: `plan/skills/plan-acceptance-shaping/SKILL.md`. (observed)
6. **Plan already names `integration-test-engineer` and `unit-test-engineer` task owners**, but no node runs them. Source: `plan/skills/plan-acceptance-shaping/`. (observed)
7. **Validate runs the full suite once, then a repair agent that may not touch tests.** A suite lock serializes suites machine-wide, and a suite after every merge multiplies suite runs. Sources: `validate/validate.dot`; `internal/store/suite_lock.go`. (observed; the load is an inference)
8. **No team or stack mentions Playwright.** Stack skills only forbid agents from running "the browser check". Searched: `teams/source` for "playwright", "e2e" and "browser". (observed; the absence is a search result)
9. **The story worker already honours `TEST_BASE_URL` and `TEST_DATABASE_URL`**, so the descriptor exports those names. Source: story-worker.md. (observed)
10. **Model tiers are a closed set** (flagship, balanced, fast), set in role frontmatter. Sources: `internal/config/tier.go`; `.aiteam/AGENT_TIERS.md`. (observed)
11. **Nothing in the repository builds databases, compose stacks or pools.** Searched: `internal/` and `docs/`. (observed; the absence is a search result)

## Impact analysis

- **Touched:**
  - `teams/source/base-team/plan/`: plan.dot (new `plan_test` node), plan.md, plan-whole, plan-evidence node-result (test plan schema) and plan-acceptance-shaping (Auto rule, task owners).
  - `teams/source/base-team/implement/`: implement.dot (new `test_prepare`, `env_prepare`, `suite_after_merge` and `triage` nodes), story-worker.md (code only), plus new test-manager and test-engineer roles and skills.
  - `teams/source/base-team/validate/`: new report sections for test-environment changes and the quarantine list; the acceptance reviewer reads the test plan.
  - Stack skills (python-fastapi first; Playwright guidance for UI stacks).
  - `internal/graphexec`: new actions.
  - `internal/submission` / plan validator: test plan fields.
  - A new factory package for the environment service.
  - `internal/store`: templates, copies, quarantine.
  - `internal/config`: disk bound, pool size.
  - Doctor: Postgres and browser availability on the host.
  - docs.
- **Depends on it:**
  - Plan publishing and sub-issue creation, which carry the test plan into each story.
  - Implement coordinator and worker paths.
  - Validate suite, review and report.
  - The suite lock.
  - #1547 per-task environments and #1546 repair routing.
  - Every team: python-fastapi, go-development, nextjs-web, dotnet-web and swift-ios.
- **Superseded:**
  - The story worker writing tests: story-worker.md lines 5, 19, 37 and 64.
  - "The factory merges without running any test."
  - The "at most one (Auto)" rule.

  Retiring these is O-04, O-05 and O-18; existing repositories keep working until adopted (K-05).
- **Data and compatibility:**
  - New store tables.
  - Plans approved before the change have no test plan. For them the Implement `test_prepare` step writes one from the criteria (agent's call), so no replanning is forced.
  - Frozen team releases keep their old flow.
  - Factory hosts need Postgres, and Playwright browsers for UI repositories. Doctor checks both.

## Suggested story split (advice for Plan, not a plan)

1. The Plan test plan: schema, `plan_test` node and the test-manager role for Plan.
2. The environment service core for Postgres: templates, pool, health checks and GC.
3. Implement flow: `test_prepare`, test engineer, code-only worker, `suite_after_merge` with the regression gate, and triage.
4. Validate report sections and quarantine.
5. Adoption of existing repositories: the `legacy` state, the adoption task and Playwright stack guidance.

## Assumptions

- q5 "s" is read as "a" (A-05).
- The owner's proposed defaults are accepted as scope (O-09 to O-12, N-03, N-04).
- The Playwright check list in O-17 and the node names above are the agent's calls; Plan may rename them.
