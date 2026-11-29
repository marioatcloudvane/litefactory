# Research brief — Focused Plan: owner-traceable scope (#1554)

Base commit: `c88501ae7bb3e39a39a358a9e6628b4733115ced`. Paths below are relative to `teams/source/` unless they start with `internal/`.
Permalink base: https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/

## Goal

Plan builds what the owner asked for and nothing more by default. Every plan item traces to an owner statement or a named hard need. Everything else is shown to the owner as an optional list, cut unless they opt in. Markdown only.

## Outcome ledger

### S-01 mode=agent-guidance, size=medium — about 14 role and skill markdown files across Research, Plan and the judge change together; no Go, no graph (agent's call)

### O-01 Owner-traceability rule in plan-evidence (owner said: proposal 1, "Every story, architecture decision, criterion and task cites either an owner statement or a named hard need: security, data loss, or correctness of the requested path.")
The plan-evidence Outcome ledger section holds the rule once. A plan item cites either an owner source (an `O-` entry, an `A-` answer, or the owner's words on the issue/thread) or `Hard need: security | data loss | requested-path correctness — <one line why>`. Anything else goes into a short **"Optional, default cut"** list in the stage comment, each item one line, that the owner can opt into by reply. Each of the four Plan roles (plan-set, plan-story, plan-technical, plan-acceptance) gets one pointer line to this rule, not a copy.

### O-02 Ledger split by source: agent's calls become `P-` proposals (owner said: proposal 2, "'(agent's call)' entries become proposals (`P-`), not `O-`. Plan covers only owner-sourced outcomes.")
- research-evidence Outcome ledger: `O-` only for outcomes backed by `(owner said: …)`; an outcome the agent decided becomes `P-nn` proposal, ending `(agent's call)`. `N-`, `K-` and `S-01` may still be agent's calls (they restrict, not add).
- research.md line 33 and line 50 follow: a reasonable detail is still an assumption, not a question; when it adds scope, it is a `P-`.
- plan-evidence: Plan covers `O-` entries; a `P-` lands in "Optional, default cut" unless it is a hard need (then it is cited as one) or the owner opted in (then cite the reply).
- Old briefs without `P-`: Plan reads `O-` entries ending `(agent's call)` as `P-` (agent's call — keeps old briefs working).

### O-03 Retirement is a task by default (owner said: proposal 2, "Retirement is a task by default, and its own story only when the owner asks for it.")
research-evidence Impact analysis "Superseded" line no longer forces its own `O-`: retirement or migration is recorded as a finding, an `O-` only if the owner asked, else a `P-`; what must keep working stays a `K-`. plan-evidence Work modes "feature that supersedes something" and plan-set Goal/plan-story-set ("a retirement or a migration" as split reason) change to: a task in the story it belongs to; its own story only when the owner asks.

### O-04 Smallest-plan rule with a named test (owner said: proposal 3, "the plan that satisfies the owner's words with the fewest new parts; one requested behavior gets one mechanism")
In plan-set and plan-technical (and the plan-technical-shaping checklist). The plan-technical stop rule ("Stop when another hour of reading would not change those answers") is replaced by this test. The plan-technical checklist (line 20, line 47, shaping skill line 8–9) limits invariants and failure behaviour to the requested path; failure handling beyond it is a hard need or optional. The vague simplicity lines (plan-set 27/67/79, plan-technical 65/70, plan-acceptance 69–70 of Must Do) are replaced by, or point at, this one test.

### O-05 Removal-first judge for Plan (owner said: proposal 4, "Add this as the first Plan question in judge.md: 'What is here that the owner did not ask for? Name each item to cut.'")
In the judge role's Plan list: this becomes the first question; the coverage question stays second. Add: a finding whose correction adds scope names something to remove, or marks the addition optional.

### O-06 Soft budgets with a justification line (owner said: proposal 5)
- At most 3 stories unless each extra story cites an owner statement (plan-set, plan-story-set). The validator's hard limit of 12 stays (see K-02); the text says 3 is the working budget and 12 the hard ceiling.
- 3–4 criteria per story (plan-acceptance line 64 "about five to seven", plan-acceptance-shaping line 21).
- About 4 tasks per story (plan-acceptance, plan-acceptance-shaping).
- A story past a budget carries one justification line citing the owner or a hard need.
- Remove "There are no numeric task or criterion limits by size" from plan-evidence Story sizing, and the matching "no numeric task-count or criterion-length rules" lines in the three shaping skills and plan-acceptance line 16 (Must Do). Budgets stay soft: never refuse, only justify.

### O-07 Owner wording as the anchor (owner said: proposal 6, "Story In-Scope items quote the owner statement, D1–D9 style. Criteria restate those words rather than the architecture.")
plan-story-shaping: each In-Scope item quotes or tightly restates the owner statement it rests on, with its tag (`O-03`, `D4`, or quote). plan-acceptance-shaping: criterion text restates the owner's words, not the architecture.

### O-08 Shorter outputs, Rulings stay (owner said: proposal 7, "Show the coverage tables only when something is uncovered or ruled. Give a rationale only for non-obvious decisions. Rulings stay mandatory.")
- plan-set Writing the Report (line 87), plan-acceptance Must Do (line 57) and plan-acceptance-shaping line 85, plus plan-evidence line 47–49: the `O-ID → story` table only when some `O-` is uncovered or ruled; otherwise one line "All O- outcomes covered". Uncovered IDs and every `Ruling:` always shown.
- plan-technical Writing the Report line 84 ("each decision with its area, the decision and the reason"): reason only where not obvious.
- plan-story line 75 and plan-technical line 83 "you must always provide all options": becomes "give the real options (usually two or three) and recommend one"; options stay required (agent's call on wording — the owner's diagnosis 7 names these lines).
- The "Optional, default cut" list is always shown when non-empty (see K-04).

### O-09 Research mode skills stop manufacturing failure and rollback scope (owner said: diagnosis 3 and Done when, "The Plan and Research role and skill texts … carry rules 1–7")
research-mode-integration "Failure modes" and research-mode-operations "Rollback": keep them as things to look at, but scope them to the requested path; anything beyond what the owner asked or a hard need is recorded as `P-` or asked as a question. plan-evidence Work modes "operations: … a rollback" gets the same limit.

### O-10 How to tell it works (owner said: "Done when … A test plan of a compact owner request yields a plan whose every item cites the owner or a hard need, with an optional list, and with fewer change-request rounds.")
Proof is an owner check on the next real compact Plan run (or a dry-run plan of a past compact request such as MAR-139): every story, decision, criterion and task carries an owner or hard-need citation; an "Optional, default cut" list appears; story/criteria/task counts sit within the soft budgets or carry a justification line; change-request rounds are compared by the owner against MAR-139/MAR-147. Plus structural checks only: skills still load, references resolve, the existing teamsource tests pass. No test pins wording.

### N-01 No graph or Go change; proposal 8 (merge stages for small stories) is out (owner said: "Change the graph or Go only if the text changes fall short." / proposal 8 "only if 1–7 fall short")

### N-02 The architecture reuse → extend → modify → new cadence is #1551's, not this issue's (owner said: "this issue is its scope half, so do not duplicate it")
Plan-technical edits here touch only the scope/stop rule and failure-behaviour limits, not the reuse cadence.

### N-03 No measurement tooling (agent's call)
The Measures list is tracked by the owner comparing plans by hand; no counter, report or log analysis is built.

### N-04 The reopen-approved-stage bug (#1535) is not fixed here (agent's call — the owner cites it as the reason creep propagates, not as scope)

### N-05 The Research judge questions and the Bug analysis questions are unchanged (agent's call — proposal 4 names only the Plan list)

### K-01 Result contracts and validators unchanged (agent's call)
`node-result.md` shapes, preflight/submit/receipt, typed set fields, size/size_reason rules, owner promotion and the four sequential stages stay as they are.

### K-02 The 12-entry story-set hard limit stays (agent's call)
It is enforced by the Go validator and pinned by `internal/teamsource/plan_set_role_test.go` (`twelve entries` passes, `thirteen` refused). The soft budget of 3 sits under it.

### K-03 Brainstorm drafts keep `O-` decisions (agent's call)
`internal/brainstorm/drafts.go` (`ledgerDiagnostics`) refuses a draft without an `O-` decision, and brainstorm-drafts tells the agent to tag them `(agent's call)`. The `P-` split applies to RESEARCH_BRIEF.md only; the brainstorm skills are not changed.

### K-04 Rulings, uncovered `O-` IDs, the optional list and the hard-need exception are never hidden (owner said: "Shorter comments must not hide Rulings." / "The hard-need exception must stay, and the optional list must stay visible")

### K-05 Existing outcome IDs and old briefs keep working (agent's call)
`S-/O-/N-/K-/A-` IDs keep their meaning; `P-` is added, never renumbering existing ones. A brief written before this change still plans (see O-02 fallback).

## Findings (observed)

All lines in the issue's diagnosis were checked against the base commit and match:
- plan-set.md lines 19–21, 50, 56, 87 — completeness duty, split reasons including "a retirement or a migration", the 1–12 limit, the O-ID table mandate. [plan-set.md](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/plan/plan-set.md#L19-L21)
- plan-evidence SKILL.md line 44 ("Narrowing … is allowed"), 47–49 (table mandate), 55–56 (retirement own task/story), 60 (operations rollback), 96–99 (no numeric limits; same stages for every size). [plan-evidence](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/plan/skills/plan-evidence/SKILL.md#L36-L63)
- plan-story-set SKILL.md lines 10–12 repeat the retirement split reason; lines 22–24 repeat the completeness duty; line 44 the 1–12 limit.
- plan-technical.md line 20 (open checklist), 47 (invariants and failure), 51 (stop rule), 83 ("always provide all options"), 84 (reason per decision). [plan-technical](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/plan/plan-technical.md#L17-L51)
- plan-technical-shaping line 7–9 repeats the checklist.
- plan-acceptance.md Must Do: O-ID table (line 57), "about five to seven" criteria (line 64), "no task-count or criterion-length rule" (line 65). plan-acceptance-shaping line 21 (five to seven), 64 and 85 (keep the outcome table).
- plan-story.md line 75 ("always provide all options").
- research-evidence SKILL.md line 19 (`(agent's call)` allowed on any entry), line 25 (retirement is its own `O-`). research.md line 33 (reasonable details are `(agent's call)` assumptions). [research-evidence](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/research/skills/research-evidence/SKILL.md#L11-L27)
- research-mode-integration line 22 (failure modes), research-mode-operations lines 17, 22 (rollback).
- factory/roles/judge.md lines 24–29: Plan questions start with coverage ("Name each promise that no story or acceptance criterion covers"); nothing asks what is unrequested. Line 33 (research: "what is missing"). [judge](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/factory/roles/judge.md#L22-L41)
- owner-report (plan copy) line 16: 120-word target, "a target, not a limit".
- The Plan graph has no judge nodes since commit 555d7b70 ("Plan: drop the advisory judges from the four sequential stages"); the judge runs when the owner asks for a challenge (`internal/factorylib/registry.go` registers `roles/judge.md`). So O-05 changes the owner-invoked review only.
- No Go code parses `O-` IDs, `Covers:` or `Ruling:` from RESEARCH_BRIEF.md or Plan output (searched `internal/` for these strings; only brainstorm drafts check an `O-` prefix). No test pins the wording being changed (searched `*_test.go` for the cited phrases). teamsource tests check that skills load, references resolve and the captured role equals the shipped file.

## Impact analysis

- **Touched:** base-team/research/research.md; research/skills/research-evidence, research-mode-integration, research-mode-operations; base-team/plan/plan-set.md, plan-story.md, plan-technical.md, plan-acceptance.md; plan/skills/plan-evidence, plan-story-set, plan-story-shaping, plan-technical-shaping, plan-acceptance-shaping; factory/roles/judge.md. Possibly plan-evidence node-result.md examples if they show an O-ID table (Plan to check). Stack teams (go-development etc.) inherit base-team; none found overriding these files (looked at `teams/source/` layout).
- **Depends on it:** every Research and Plan run on every team; the owner-invoked judge on Plan results. Brainstorm reads research-evidence's ledger rules via brainstorm-drafts (K-03).
- **Superseded:** the completeness-as-duty wording, the "retirement is its own O-/story" rule, the plan-technical stop rule, "no numeric limits", the 5–7 criteria ceiling, and the mandatory O-ID table. Nothing to migrate; old briefs keep working (K-05).
- **Data and compatibility:** no data. Plans already approved are untouched; the change applies to runs after the team release that carries it.

## Inferred / unavailable

- Inferred (from the issue, not observed): MAR-139 story-006 came from the retirement rule, and the MAR-147 machinery from the integration/operations mode skills and the open technical checklist. The Linear transcripts are not readable from here.
- Inferred: demoting agent's calls to `P-` will raise Research questions somewhat; the owner accepted that cost in the issue.

## Assumptions

- `N-`, `K-` and `S-01` may stay agent's calls; only added outcomes become `P-` (agent's call: restrictions do not grow scope).
- "Hard need" is exactly the three the owner named; Plan does not add more categories (agent's call).
- The owner opts into an optional item by a normal reply on the stage; no new command (agent's call).
