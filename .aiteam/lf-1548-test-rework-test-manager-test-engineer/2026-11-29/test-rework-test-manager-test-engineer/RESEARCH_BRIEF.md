# Research brief — #1548 Test rework: test manager, test engineer, code-only implementers, factory test-environment service

Status: waiting for owner answers (q1–q5). Design scope only; implementation follows as separate stories together with #1547.

Reference material: [ENV_SERVICE_INTERFACE.md](ENV_SERVICE_INTERFACE.md) — calls, descriptor, hash inputs, health checks, triggers.

## Outcome ledger

### S-01 mode=feature+agent-guidance+operations, size=large — new roles and graph nodes, a new factory service, and a changed implementer contract; independent parts must be split into stories (agent's call)

### O-01 Three separate roles exist: test manager, test engineer, implementation engineer, each with the "does / never does" limits of owner decision 4 (owner said: issue #1548 decision 4)

### O-02 The test manager writes the test scope from the acceptance criteria and the technical stage before any story worker starts, with no extra owner approval step (owner said: decisions 3 and 5)

### O-03 The test engineer writes integration and end-to-end tests from that scope in parallel with Implement; they start red and implementers make them green (owner said: decision 5)

### O-04 Story workers write product code only and run the test engineer's tests on their own environment copy until green; they never write or change tests (owner said: decision 4; unit-test ownership pending q3)

### O-05 The whole suite runs on the feature branch after every story merge, not only once in Validate (owner said: decision 5; blocking behaviour pending q2)

### O-06 Every failure is triaged by the test manager, who never edits a test, and routed: test wrong → test engineer with reasoning; product wrong → implementation engineer with behaviour, criterion and likely location; spans stories → integration repair step of #1546 (owner said: decision 6)

### O-07 The factory provides a test-environment service for every installation and repository: builds template databases from named-state seeds, hands out health-checked copies via `request(state)` / `release(id, dirty)`, keeps a warm pool, garbage-collects with a disk bound, and rebuilds on the listed triggers (owner said: decision 1 and the interface sketch)

### O-08 An agent (the test engineer) writes and maintains named-state definitions and seed code, compose files, health checks and per-repository environment configuration; when a build or health check fails it repairs the template, never product code (owner said: decision 2)

### O-09 Named states are code in the app repository; every test declares its state and a test without a declaration fails collection (owner proposed default, accepted as scope unless corrected; migration of existing tests pending q4)

### O-10 Template identity is a hash of migrations, seed code, auth config and any input the state declares; a hash change forces a rebuild (owner proposed default)

### O-11 Tests run in random order and in parallel; a nightly run uses several random seeds (owner proposed default)

### O-12 Only the test manager may quarantine a flaky test, always with an issue and a 7-day expiry; the quarantine list appears in every Validate report (owner proposed default)

### O-13 The test manager's environment and pipeline changes land on the feature branch and appear as their own section in the Validate report (owner said: decision 3)

### O-14 Existing repositories get a defined migration path for implementer-written tests into named states (owner said: open decision 3; route pending q4)

### O-15 The design is presented to and approved by the owner before implementation stories start (owner said: "Done when")

### N-01 CI/CD pipelines and per-task environment provisioning themselves — covered by #1547; this issue consumes them (owner said: issue context)

### N-02 Validate-to-Implement repair routing, execution authority and evidence handoff — covered by #1546; triage only hands "spans stories" failures to it (owner said: issue context)

### N-03 Schemathesis API contract tests — phase 2, after named states exist (owner proposed default)

### N-04 pytest-testmon impact selection as a gate — fast feedback inside a story only; the post-merge gate is always the full suite (owner proposed default)

### N-05 Writing code, stories or the implementation plan in this Research (agent's call)

### N-06 Coding agents mutating shared seeds ad hoc — a new or changed state is test-engineer code that goes through review (owner said: interface sketch)

### K-01 Validate keeps its one full-suite run on one exact commit, its three read-only reviewers and its owner-side delivery commands; the post-merge suite adds to it, it does not replace it (agent's call)

### K-02 Validate repair keeps its limits, including "no deleted or skipped test" and "no changed acceptance criterion" (agent's call; source: validate.dot repair_check `lf_forbid`)

### K-03 Graph files stay the only place the flow lives; Go supplies steps and never picks the next step (agent's call; source: implement.dot / validate.dot headers)

### K-04 Plan's four owner gates and acceptance criterion format (AC-nnn, Auto/Manual) stay; the test scope is derived from them, not a fifth owner gate (owner said: decision 3 "no extra owner approval step")

### K-05 Existing repositories and teams without named states keep working until migrated (agent's call; depends on q4)

### K-06 Agents never run the repository's full check themselves; the factory runs the suite (agent's call; source: commit 39b50d1d)

## Key findings (observed at commit c88501ae)

1. **Today the story worker writes its own tests and is the only tester before Validate.** Its role says: "You are the only one who tests this story. The factory merges your branch without running any test." — `teams/source/base-team/implement/story-worker.md` lines 5, 19, 24. This is the exact gap MAR-139 hit. (observed)
2. **Implement graph has no test step between merges.** Coordinator path is `sync_start → merge → ready → await → handoff`; worker path is `budget → worker_agent → worker_result → story_done`. — `teams/source/base-team/implement/implement.dot` lines 40–76. New nodes (test manager scope, environment prepare, test engineer, post-merge suite, triage) fit on the coordinator path; graph files decide flow (K-03). (observed)
3. **Validate runs the full suite once on one exact commit, then a write-access repair agent with a 2-round bound that may not touch tests.** — `teams/source/base-team/validate/validate.dot` lines 1–66; `internal/graphexec/validate_suite.go`. There is a machine-wide suite lock (`internal/store/suite_lock.go`), relevant because a suite per merge multiplies suite runs. (observed)
4. **Plan already names three engineer task owners** — `implementation-engineer`, `integration-test-engineer`, `unit-test-engineer` — as task-owner resources of acceptance shaping, but no graph node runs a test engineer. — `teams/source/base-team/plan/skills/plan-acceptance-shaping/`. Plan tasks can therefore already be assigned to a test owner; the new roles reuse these names. (observed)
5. **Acceptance criteria are mostly (Manual) with at most one (Auto) end-to-end per story.** — plan-acceptance-shaping SKILL.md. The test manager's scope must turn criteria plus the technical stage into a test list; it is not a 1:1 copy of (Auto) criteria. (observed; inference about the mapping)
6. **Model tiers are closed: flagship, balanced, fast**, set per role in frontmatter. — `internal/config/tier.go`; `.aiteam/AGENT_TIERS.md`. Commit 12129c83 moved teams back to "five agreed flagship roles", so adding roles and tiers is an owner-visible change. (observed)
7. **Stack profiles already let the factory run setup and checks deterministically** (python-fastapi: backend sync, format, lint, tests). — `teams/source/python-fastapi/stack-profile.json`. The environment service is a new factory capability next to these; nothing in the repository today builds databases, compose stacks or pools (searched `internal/` and `docs/` for compose, Postgres, `TEST_DATABASE_URL`: only the story worker's rule that a real test DB needs `TEST_DATABASE_URL`). (observed; absence is a search result, not proof)
8. **The story worker already honours `TEST_BASE_URL` and `TEST_DATABASE_URL`**, so the descriptor should export those names. — story-worker.md line 71. (observed)
9. **#1546 and #1547 exist** (titles: "Fix Validate-to-Implement repair routing, execution authority and evidence handoff"; "CI/CD with per-task test and acceptance environments, configurable domain and a test-environment agent"). Their bodies were not readable here. #1547 mentions "a test-environment agent": that agent and this issue's test engineer must be one role, not two. (observed titles; inference)

## Recommended design (agent's call, open to owner correction)

```
Plan approved → Implement coordinator:
  sync_start → test_manager (scope + env needs) → env_prepare (factory: build templates, health)
            → test_engineer (writes red tests, states, pipelines) ‖ story workers (code only)
  each story merge → full suite on feature branch → green: continue | red: test_manager triage
  triage → test engineer | story worker (reopened with instructions) | #1546 integration repair
→ Validate (unchanged gates; new sections: test-environment changes, quarantine list)
```

- Test manager: flagship tier, read-only on code and tests, budget near the story worker's (120 min) for scope, short (≈15 min) per triage. (agent's call)
- Test engineer: balanced tier, write access limited to test, state and pipeline files. (agent's call; "cost-efficient coding model" per decision 4)
- Scope stored as a session artifact on the parent (like RESEARCH_BRIEF.md), versioned, listed per story so each worker sees which tests and states it must turn green. (agent's call)
- Hand-off to Implement: the story worker gets the descriptor through env vars from `request(state)`; it never builds environments. (agent's call)
- Stack scope: role and flow generic; the environment service's first backend is Postgres template databases (pending q1).

## Impact analysis

- **Touched:** `teams/source/base-team/implement/` (implement.dot, story-worker.md, new test-manager and test-engineer roles and skills), `teams/source/base-team/validate/` (report sections, triage instead of or before repair), `teams/source/base-team/plan/skills/plan-acceptance-shaping/` (task owners), stack skills (python-fastapi first), `internal/graphexec` (new actions: env prepare, post-merge suite, triage routing), new factory package for the environment service, `internal/store` (pool, template and quarantine state), `internal/config` (service config, disk bound), docs.
- **Depends on it:** Implement coordinator and worker paths, Validate suite and report, suite lock, #1547 per-task environments, #1546 repair routing, every repository team (python-fastapi, go-development, nextjs-web, dotnet-web, swift-ios).
- **Superseded:** story worker writing its own tests (story-worker.md lines 5, 19, 37, 64); "factory merges without running any test". Retiring them is O-04 / O-05; existing behaviour must keep working for unmigrated repositories (K-05).
- **Data and compatibility:** new store tables for templates, copies, quarantine; existing team releases (e.g. `internal/turn/testdata/implement-v1.0.2`) are frozen captures and keep their old flow; installations need Postgres (and probably Docker via #1547) available on the factory host — a new host requirement to be checked by doctor.

## Assumptions

- No owner answers yet (no A- entries); everything under "Recommended design" is the agent's call until the owner answers.
- The owner's "Defaults proposed" are accepted as scope unless the owner corrects them (recorded as O-09–O-12, N-03, N-04).
