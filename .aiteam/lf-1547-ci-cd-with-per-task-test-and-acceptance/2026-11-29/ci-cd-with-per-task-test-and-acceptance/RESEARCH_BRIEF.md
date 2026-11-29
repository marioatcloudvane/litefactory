# Research brief — #1547 CI/CD with per-task test and acceptance environments

Status: **waiting on owner** (5 questions, see "Open questions"). Design only; no implementation is started by this issue. Code facts are at commit `c88501ae7bb3e39a39a358a9e6628b4733115ced`.

Reference material for Plan: [environment-design.md](environment-design.md) (configuration sketch, lifecycle states, flow placement).

## Outcome ledger

### S-01 mode=operations+feature+agent-guidance, size=large — new CI/CD flow, a new factory capability (environment lifecycle) and a new team role; the deliverable of this issue is an approved design, built later as separate stories (owner said: "Done when: The owner has approved a design … Implementation follows as separate stories.")

### O-01 Combined code is tested before the final Validate
After every story merge into the feature branch, the full suite runs on the merged head, and a red result stops further merges and is reported on the parent issue. This is the gap that let MAR-139 reach Validate with 42 failures. (owner said: "Nobody tested the combined code before the final Validate")

### O-02 Integration branch per repository
A repository can declare an integration branch (e.g. `stage`). Factory PRs then target it; promotion to `main` is a separate step. Repositories that declare nothing keep targeting their current base. No extra `testing` branch. (owner said: "`stage` is the integration branch … No extra `testing` branch."; per-repository opt-in is agent's call)

### O-03 Required PR checks
Every PR into the integration branch runs the full suite as a required status check with "branch must be up to date" on, admins included, and no path filter on required workflows. (owner said: best-practice findings, "PR checks")

### O-04 Configurable environments
Base URL, routing style (`path` now, `subdomain` later) and ingress adapter (`nginx` first) are installation configuration; per-service compose file, health path, seed state and e2e kind are repository configuration. Nothing installation-specific is hard-coded. (owner said: decision 1)

### O-05 One environment per task, path-routed
Each task gets `<base_url>/<service>/<task>` (e.g. `stage.cloudvane.at/cockpit/mar-139`), its own Compose project, network, Postgres, volume and secrets, no published host ports, resource limits, `X-Robots-Tag: noindex`, outbound mail and webhooks off, no production data. (owner said: decisions 2, 3; security findings)

### O-06 Cap and TTL
A configurable cap on concurrent environments and a TTL. Defaults `max_concurrent: 3`, `ttl_hours: 72`. When the cap is reached, the new request waits and the owner is told which environments hold the slots. (owner said: decision 3; defaults and wait behaviour agent's call — open decision 7)

### O-07 Pipeline per task
Stages in order: integration tests on a fresh seeded database → end-to-end tests (Playwright for UI services, CLI/API for the factory) → acceptance instance with the URL posted on the issue → teardown after ship or reject. Each stage is a gate; a failed gate stops the later ones. (owner said: decision 4)

### O-08 Build once, promote by digest
One image digest per candidate; every environment and production run that same digest; production never rebuilds. Old images are pruned but the last N kept for rollback. (owner said: best-practice findings)

### O-09 Deploy gates and rollback
Container health check → HTTPS check through the ingress → smoke tests. On failure roll back to the previous digest (production) or tear down (task environment). Reuse the existing infra gates rather than rebuilding them. (owner said: "Infra already does this; reuse it.")

### O-10 Teardown is complete and deterministic
Ship, reject or TTL expiry removes container, database, volume, secrets and route. Building and tearing down is factory mechanics with a durable record per environment, never agent improvisation. (owner said: decisions 4.4 and 5)

### O-11 Test-environment agent in the team
A dedicated role keeps workflows, compose files, seed states and environment config current when services, migrations or dependencies change. It files a Bug when an environment breaks. It never changes product code and never builds or tears down environments itself. (owner said: decision 5)

### O-12 Path-routing readiness is a deploy requirement
Every service deployed this way runs under a subpath: FastAPI `root_path`, relative frontend URLs, path-scoped cookies, prefix-aware CSP and redirects. This lands as stack guidance (python-fastapi, nextjs-web, dotnet-web) and as a smoke check, not as factory code. (owner said: "This is a requirement for every service the factory deploys this way.")

### O-13 Single-host operations
Concurrency group per environment, resource limits on every environment, disk pruning with last-N retention, and an external uptime check for the host. (owner said: single-host pitfalls)

### N-01 No test-framework rework here
Named test states, prepared test databases and the test-environment service belong to the companion issue (not yet filed). This issue only consumes a `seed_state` name. (owner said: "A companion issue covers the test rework")

### N-02 No implementation in this issue
This issue ends with an approved design; stories come later. (owner said: "do not start implementation automatically")

### N-03 No subdomain routing and no Traefik adapter in the first build
Config keeps the slot (`routing`, `ingress`) so they can be added; only `path` + `nginx` are built first. (agent's call)

### N-04 No production data copies
No anonymisation pipeline is built; production data is simply never used. (owner said: "No production data")

### N-05 No browser e2e for the factory itself
The factory has no UI; its e2e stage is CLI/API. (owner said: decision 4.2)

### K-01 Repositories without an `environments` block behave exactly as today
Same base branch, same Implement, Validate and delivery flow. (agent's call)

### K-02 Owner authority over delivery stays as it is
`/validate-push`, `/validate-merge`, `/validate-close`, `/validate-ship` and `ship` keep their meaning; an agent's words never approve. (source: docs/workflow/delivery.md)

### K-03 Validate stays read-only
Its reviewers do not gain shell or deploy rights; any environment work is a separate factory step. (source: docs/configuration/config-yaml.md, validate profile rules)

### K-04 No secret values in config or briefs
Secrets by reference only (Keychain or env-var name), as config already enforces. (source: docs/configuration/config-yaml.md "No secrets in the file")

### K-05 Production keeps running throughout
Test environments never share network, database or secrets with production and cannot starve it. (owner said: resource limits finding)

### K-06 Fork PRs never run code on the production host
(owner said: OWASP finding)

## Open questions (sent to owner this turn)

- q1 business — Who promotes `stage` to production? Recommended: the owner merges a `stage` → `main` PR by hand.
- q2 technical — Who runs the environment mechanics on the host? Recommended: the factory triggers the repository's GitHub Actions workflow on the self-hosted runner and watches the result.
- q3 technical — Where are images built and PR checks run? Recommended: GitHub-hosted `ubuntu-24.04-arm` runners, images in GHCR, the host pulls by digest.
- q4 technical — How are environments protected? Recommended: basic auth on every environment, IP allowlist optional in config.
- q5 business — When does the acceptance environment come up and go down? Recommended: automatically after Validate ends assessed; URL in the Validate report; teardown on close, `/validate-implement` or TTL.

Settled by agent (owner may overrule): open decision 5 → per-repository opt-in (O-02); 6 → expand/contract is required for repos with environments, enforced as plan/review guidance not a hard gate (A-assumption below); 7 → 3 and 72 h (O-06).

### Assumptions (agent's call)
- AS-1 Expand/contract migrations are required guidance in planning and Validate architecture review for repositories with environments; not a mechanical gate.
- AS-2 The first service on this flow is Cockpit; the factory repo adopts O-01–O-03 first because it has no deployable UI.
- AS-3 Environment names are `<service>-<task-slug>` lowercased, which is also the Compose project name and route path.

## Findings (observed unless marked)

1. **Stories merge untested.** The Implement coordinator's `merge` step merges finished story branches into the feature branch and loops straight to the next merge; no check runs on the merged head. Only Validate's `suite` tests combined code. — `teams/source/base-team/implement/implement.dot` (nodes `merge`, `ready`, `sync_done`); `teams/source/base-team/validate/validate.dot` (node `suite`).
2. **Story workers test only their own story.** The worker runs "the tests the Goal names" and the linter on changed packages. — `teams/source/base-team/implement/story-worker.md` line 65. Related open issue: #1503 (full runs of touched packages in an isolated runner) — overlaps O-01, Plan should coordinate.
3. **Base branch is already per repository.** `repo add --base` and `settings.default_base_branch` set it; sync uses it. O-02 is mostly a registration change plus making the comment text in `implement.dot` say "base" instead of "main". — `docs/configuration/config-yaml.md` (settings table), `docs/guides/sync-and-conflicts.md`.
4. **Current CI is report-only, push-to-main, x86.** `check.yml` runs `make check` on `push: [main]` on `ubuntu-latest`, is explicitly not a required status, and opens a "main is red" issue on failure. — `.github/workflows/check.yml`.
5. **Factory CI access is read-only.** `cimonitor.Reader` only inspects repositories, workflows and runs; there is no dispatch or write method. Q2 option (a) needs a new `workflow_dispatch` call and `actions: write` on the factory token. — `internal/cimonitor/observer.go`, `internal/config/alerts.go` (`CITarget`).
6. **Factory checks run with network off.** Bug checks run in the Codex sandbox, network default `false`; factory steps today cannot reach Docker or a remote host. — `docs/configuration/config-yaml.md` `bug_checks`.
7. **Repository config home exists.** Repo-local factory files live in `.litefactory/` (`bug-checks.yaml`, `stack.overrides.json`) and are read from the admitted commit. The `services:` block belongs there; the `environments:` block in installation `config.yaml`. — `docs/bug-checks.md`, `docs/stack-profiles.md`.
8. **Test URLs already have a convention.** Story workers must use `TEST_BASE_URL` / `TEST_DATABASE_URL` and refuse when missing. The environment stages should provide exactly these names. — `story-worker.md` line 71.
9. **No environment code exists.** No compose, ingress, nginx, Playwright or `stage.cloudvane` reference outside docs/skills ("ingress" hits are ticket ingress). — repo-wide grep.
10. **Team roles.** Project roles live in `teams/source/base-team/<mode>/`; factory-wide roles in `teams/source/factory/roles/` with a fixed layout checked at install. The test-environment agent edits repository files, so it is a project-team role, not a factory-library role (inferred). — `teams/source/factory/README.md`.
11. **Infra repo not reachable.** The existing health/HTTPS/rollback gates live outside this repository; their reuse is an owner-side step to verify. (unavailable evidence)

## Impact analysis

- **Touched:** `.github/workflows/` (new PR-check and deploy/env workflows); `internal/config` (new `environments` block); a new `.litefactory/services.yaml`-style repo file and its parser; `internal/graphexec` + `implement.dot` (post-merge check, O-01); `validate.dot` + delivery (env up / teardown hooks, O-07/O-10); `internal/github` (workflow dispatch, if q2=a); store (environment records, cap, TTL sweep); team source (new role + skill; path-routing guidance in python-fastapi, nextjs-web, dotnet-web stacks); docs (`configuration/config-yaml.md`, `workflow/`, `operations/`).
- **Depends on it:** Implement coordinator and Validate owner loop; delivery `merge`/`close`; cleanup/housekeeping (TTL sweep fits beside `docs/operations/cleanup.md`); alerts (env failures, host down).
- **Superseded:** report-only `check.yml` on main becomes the required PR check on the integration branch; the "main is red" reporter stays for promotion pushes. Retiring it is part of O-03.
- **Data and compatibility:** new store tables for environments; existing installations without the block are unaffected (K-01); team release must carry the new role; repository registrations for opted-in repos change base to `stage`.
