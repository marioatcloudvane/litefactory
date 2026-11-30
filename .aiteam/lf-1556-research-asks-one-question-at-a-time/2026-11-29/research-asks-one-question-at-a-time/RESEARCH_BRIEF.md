# Research brief — Research asks one question at a time (#1556)

Status: one owner question open (q1, the meaning of "second state"). Everything else below is settled from the issue text or recorded as the agent's call.

## Outcome ledger

### S-01 mode=agent-guidance+change, size=medium — mostly Research role and skill Markdown, plus two small Go touches in the question comment and a doc refresh (agent's call)

### O-01 Research posts exactly one question per ask turn, the one whose answer changes or removes the most other open questions; ties go to the biggest scope impact, then business before technical (owner said: issue #1556, "Target design" 3)

### O-02 Every open question lives in a question ledger file, RESEARCH_QUESTIONS.md, next to RESEARCH_BRIEF.md, declared in the result artifacts so the owner gets a link (owner said: issue #1556, "Target design" 2; separate file is agent's call, see D-03)
Each entry: stable `Q-nn` id, options, recommended option, status (open, asked, answered, dropped with reason, assumed), "depends on Q-xx". Rewritten whole every turn, like the brief.

### O-03 After each answer Research records the `A-nn` entry, drops or rewrites resolved questions, re-ranks the rest, then asks one follow-up on the same topic (if the answer opened a new fork) or the next top question (owner said: issue #1556, "Target design" 4)

### O-04 Stop rule: Research finishes when no remaining question would change the goal, the in-scope list or the out-of-scope list; leftovers become recorded assumptions in the brief (owner said: issue #1556, "Target design" 5)
Assumptions are written as `(agent's call)` entries today. If #1554 lands its `P-` proposal entries first, use those instead (agent's call).

### O-05 `proceed` ends the dialogue: every open ledger question takes its recommended answer, recorded as an assumption, and Research finishes in that turn; answering only the posted question keeps the loop going (owner said: issue #1556, "Target design" 6)

### O-06 First turn reads only enough to form good questions, then goes into the dialogue; full shaping happens once the dialogue ends (owner said: issue #1556, "Target design" 1 — pending confirmation in q1)

### O-07 The factory's question comment wording fits one question: the "Next" line says `proceed` accepts the recommended answers for all remaining questions in the linked ledger, and the heading drops "Question 1" numbering when only one question is posted (owner said: issue #1556, "What changes where — Go, small")

### O-08 The ledger link shows a readable label ("Question ledger") in the Saved documents list (agent's call)
Today an unknown artifact kind already works and shows the raw kind as its label; this adds one label entry.

### O-09 docs/workflow/research-graph.md describes the current one-agent Research and the one-question dialogue, replacing the stale two-stage text (owner said: issue #1556, "Refresh the stale docs/workflow/research-graph.md")

### N-01 No change to the Research graph (DOT): the ask, wait, resume loop already does what is needed (owner said: issue #1556, "DOT: no change")

### N-02 No Go-enforced one-question cap now; Markdown guidance first, a Go cap is a later fallback only if agents ignore it (agent's call, following the issue's "fallback" wording)

### N-03 Plan (plan-set, plan-story) and brainstorm drafts keep their current batched "yes to all" questions; the parallel Plan changes are filed separately (#1554, #1555) (agent's call)

### N-04 No hard cap on the number of question rounds; the stop rule, `proceed` and the existing per-instance step budget are the limits (agent's call — owner may overturn)

### N-05 The shared run-rules skill ("Batch all questions into one result") is not edited; Research's role text overrides it through the existing "The role wins" clause (owner said: issue #1556, "Rely on the existing 'the role wins' clause")

### K-01 The Research result contract stays: ask = incomplete with at least one question and a reason; done = completed with no questions; RESEARCH_BRIEF.md is written before either shape (agent's call)

### K-02 A request that needs no owner answer still finishes in one turn without asking (agent's call)

### K-03 The brief's `S-/O-/N-/K-/A-` ledger, its stable IDs and verbatim `A-` quotes stay as they are; the ledger is added next to it, not instead of it (agent's call)

### K-04 Owner reply handling stays: answers by option id, in own words, or `proceed`; Go does not parse option ids (agent's call)

### K-05 Plan's and other roles' question behaviour is unchanged (agent's call)

## Open question

- **q1 (business):** what "go directly into the second state" means — see options in the posted question. Recommended: a light reading pass, then the first question; full shaping only after the dialogue.

## Decisions settled without asking (from the issue's open decisions)

- **D-02 `proceed`:** accepts all remaining recommendations — the issue's own target design 6 says so (O-05).
- **D-03 separate file vs brief section:** separate file. The ledger changes every turn and is a working list; the brief is the scope Plan reads. Keeping them apart keeps the brief clean. Both are rewritten in the same turn to stop drift (agent's call).
- **D-04 scope:** Research only (N-03).
- **D-05 round cap:** none (N-04).
- **D-06 Go cap:** Markdown only for now (N-02).

## Before → after

| Point | Today | After |
|---|---|---|
| Turn order | investigate, pick mode, shape, write brief, then ask or finish | light read, build ledger, ask top question; shape fully when the dialogue ends |
| Questions per comment | up to about five, one round | exactly one |
| Open questions | only in the result | ledger file, linked |
| After an answer | agent folds answers in, may ask another batch | record A-, prune and re-rank ledger, ask follow-up or next |
| `proceed` | assume recommended answers for posted questions | assume recommended answers for all open ledger questions, finish |
| Comment "Next" line | "…say `proceed` to let the factory assume the recommended answers" | same idea, but for all remaining questions in the linked ledger |

```mermaid
flowchart LR
  R["light read"] --> L["write ledger + draft brief"]
  L --> Q["post top question"]
  Q --> W["owner answers"]
  W --> U["record A-, prune, re-rank"]
  U -->|"open fork or top question left"| Q
  U -->|"stop rule or proceed"| F["shape full brief, finish"]
```

## Impact analysis

**Touched (observed):**
- Research role turn order and ask rules: [research.md:21-37](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/research/research.md#L21-L37) ("Ask in one round, at most about five questions" at line 34, "so 'yes to all' works" at line 35).
- Result shapes: [node-result.md](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/research/skills/research-evidence/node-result.md) — question shape and artifacts.
- Ledger rules: [research-evidence SKILL.md](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/research/skills/research-evidence/SKILL.md) — add Q-ledger rules next to the outcome ledger.
- Comment rendering: [research_comments.go:389-420](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/research_comments.go#L389-L420) numbers every question "Question N"; [research_comments.go:461](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/research_comments.go#L461) holds the `proceed` wording; [research_comments.go:338-342](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/research_comments.go#L338-L342) holds the artifact labels.
- Render test that checks question comments: `internal/turn/research_comment_render_test.go` (asserts "## Why I need your input"; any heading change needs it checked).
- Stale doc: [docs/workflow/research-graph.md:9-12](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/docs/workflow/research-graph.md#L9-L12) still describes two stages and `RESEARCH_TECHNICAL.md`.

**Depends on it (observed):**
- Routing: [workflow_policy.go:191-199](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/workflow_policy.go#L191-L199) — ask needs incomplete plus at least one question; no count cap. One question fits unchanged.
- Resume: [research_owner_resume.go:122-134](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/research_owner_resume.go#L122-L134) — hands back saved findings and the owner reply as a note. The agent re-reads the ledger file from the worktree; no change needed.
- Artifact validation: [research_artifacts.go](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/internal/turn/research_artifacts.go) checks only that a path is a regular file inside the session directory; there is no kind allow-list. A second artifact needs no new validation (observed).
- Plan reads RESEARCH_BRIEF.md and its `O-` IDs; it does not read the ledger (inferred: no Plan file references a questions file).

**Superseded:** the batched-questions rule in the Research role, and the two-stage text in the doc. Nothing else to retire.

**Data and compatibility:** none found. A Research already waiting on a batched question resumes under the new role text and simply carries on one question at a time (inferred). The `/research` command, graph and stored result shapes are unchanged. Team release: the role and skill Markdown ship with the next base-team release.

## Findings

- The issue's analysis of today's behaviour is accurate at commit c88501ae (observed: all cited lines read and match).
- The shared run-rules skill says "Batch all questions into one result" (line 68) and "The role wins" (line 88): [run-rules SKILL.md](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/shared/skills/run-rules/SKILL.md#L60-L88). A Research role rule overrides it without editing the shared skill (observed).
- Plan uses the same "yes to all" batching: [plan-story.md:75](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/plan/plan-story.md#L75), [plan-set.md:85](https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/teams/source/base-team/plan/plan-set.md#L85) — left alone (N-03).
- Research became one agent node in commit 45868579 ("Rework: Research is one agent node"); the old shaping stage was the owner dialogue the issue calls the "second state" (observed from git log; meaning pending q1).
- Risks the owner named still stand: more round trips (each a flagship run plus owner wait), a Markdown rule the agent may ignore (fallback N-02), a lighter first read may ask what code would answer, and ledger/brief drift (both rewritten in one turn).

## How to tell it works

Run Research on a request with at least two real decisions. Expect: the first comment carries exactly one question and a link to the question ledger; the ledger lists the other questions with status and dependencies; after an answer, the next comment asks a follow-up or the next top question and the ledger shows the answered and dropped entries; replying `proceed` finishes with the remaining recommendations recorded as assumptions.
