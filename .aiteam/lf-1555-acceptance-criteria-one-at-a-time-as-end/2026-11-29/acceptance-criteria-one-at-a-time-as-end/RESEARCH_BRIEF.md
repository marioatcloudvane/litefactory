# Research brief — #1555 Acceptance criteria one at a time as end-user cards

Status: waiting for the owner on two questions (q1, q2). Everything else is settled or assumed below.
Evidence commit: `c88501ae7bb3e39a39a358a9e6628b4733115ced` (main at research time). Permalink base:
`https://github.com/marioatcloudvane/litefactory/blob/c88501ae7bb3e39a39a358a9e6628b4733115ced/`

## Outcome ledger

### S-01 mode=agent-guidance+change, size=medium — Plan acceptance role and skill text change how criteria are proposed; a small Go change in the story renderer shows the card; no graph change (agent's call)

### O-01 The acceptance agent proposes criteria one card per ask, most important user outcome first (owner said: "the acceptance criteria should come in one at a time")
Each ask carries exactly one new card plus a short "agreed so far" list of the cards already answered. The owner answers approve / correct / drop. After the last card the agent returns `done` with the criteria, tasks and assembled plan. Scope of "every story" depends on q1.

### O-02 Each card is written for the end user, about 120 words, with five parts (owner said: "with a better description that is more focused on the end user, and with more detail on how each criterion is validated and what 'done' means")
- **Goal** — the owner's words, quoted.
- **Scenario** — given / when / then, or numbered steps.
- **Validated by** — an automated test (kind and working name) or an owner check with exact numbered steps.
- **Done means** — the visible result and the evidence Validate will show.
- **Not covered** — what this criterion deliberately does not promise.
The criterion `text` stays one sentence ending in the literal `(Auto)` or `(Manual)`; the other parts go into `proof_method` as labelled lines (see O-05).

### O-03 Stop at 3–4 criteria per story (owner said: "Stop at 3–4 criteria (#1554)")
Replaces "about five to seven" in the role and the shaping skill. This issue adopts the count so it does not wait on #1554 (agent's call); whichever lands second keeps the same number.

### O-04 The frozen story shows each card, not only a one-line checkbox (owner said: "The frozen story renders the cards")
The card is rendered in its own section directly after the criteria list, keyed by criterion ID — **not** as lines under each checkbox (see finding F-03). The proof method stops being filed as an architecture constraint, so it appears once.

### O-05 No typed-schema change now: card parts travel as labelled text in `proof_method` (agent's call)
Reason: stored story content is strictly decoded — every field is required and unknown fields are refused (F-04). A new typed field means a content-version bump and a decoder for old stories. Not worth it for this issue. Typed fields can follow later (N-03).

### O-06 Validate repeats the card's steps and expected result beside `/validate-check` (owner said: "Validate repeats each card's steps beside `/validate-check`")
Guidance change in the validate-report skill (check-pass / check-fail action). The command itself is unchanged.

### O-07 Owner-check steps name "the review environment" generically until #1547 lands (agent's call)
#1547 is still in Research. Steps must not promise a URL that does not exist. When #1547 lands, its work adds the URL.

### O-08 Card answers are guidance; `/approve-plan` still freezes the set — no fourth stage (owner said: "Card answers are guidance, not approval, so there is still no fourth stage")

### O-09 After a correction: pending q2.

### N-01 No graph (DOT) change (owner said: "No DOT change"; and "Avoid graph edits: they strand running tasks")

### N-02 The "at most one (Auto)" cap stays until #1548 lands (owner said: "Until #1548 lands, keep the cap"). Lifting it in the story worker and implement-result is #1548's job.

### N-03 No typed `scenario` / `done` / `not_covered` fields in stored content in this issue (agent's call, see O-05)

### N-04 The comment race (two quick owner replies start two runs) is not fixed here (agent's call) — separate factory issue if needed.

### N-05 No test-manager scope entries (#1548) and no per-task environment (#1547) are built here; the card is only shaped so they can consume it later (agent's call)

### K-01 `(Auto)` / `(Manual)` stay as literal text at the end of the criterion `text` — Validate decides "needs an executed check" from them (F-05) (agent's call)
### K-02 Criterion IDs `AC-` + 3 digits, task-to-criterion links and `Covers: O-…` notes stay as they are; a dropped card that was the only cover of an `O-` must surface as an uncovered outcome or a `Ruling`, never silently vanish (agent's call)
### K-03 The `## Acceptance Criteria` section of a frozen story keeps one line per criterion (F-03) (agent's call)
### K-04 Stored typed content (version 2) of existing stories keeps decoding unchanged; already-frozen story bodies are not re-rendered (agent's call)
### K-05 The ask result shape stays as is: incomplete, reason, questions, empty `payload.plan`, no story branch (F-06) (agent's call)
### K-06 `/approve-plan` and `/validate-check <revision> <item> pass|fail -- <evidence>` keep their syntax (owner said: "The command is unchanged")

## Open questions for the owner
- q1 (business): One card at a time for every story, or only M and L?
- q2 (business): After a correction, show the corrected card again or move on?

## Findings (observed unless marked)

**F-01 Flow today.** The acceptance agent returns `ask` (run ends at `waiting`) or `done` (draft saved, one `/approve-plan` gate). `plan.dot` lines 55–61 and 137–145. Every ask ends the run; the owner's reply starts a new run.
Source: `teams/source/base-team/plan/plan.dot`.

**F-02 Pass limit is not a blocker.** The issue listed it as unverified. The stop notice says the stage "ran out of passes **in this run**" (`internal/turn/plan_graph_notices.go:455`), and each ask ends the run (F-01). So 4–5 asks are 4–5 separate runs, each with a fresh loop budget. Observed text + inference from graph shape; not exercised.

**F-03 The frozen criteria section is parsed line by line.** `internal/planbrief/acceptance.go:36–108`: inside `## Acceptance Criteria`, every non-blank line becomes its own criterion; a line starting with `#`, `>` or `<` is an error. It is read for legacy (v1) stories (`internal/turn/typed_criteria.go:72`) and for every story with no Validate decision yet (`internal/turn/owner_exceptions.go:213`). So printing "Scenario: …" lines under each checkbox would create fake criteria that need executed checks. The card must sit in a separate `##` section. This corrects the issue's "print under each checkbox".

**F-04 Typed content is strict.** `internal/planbrief/typed_decode.go:37–90`: unknown key refused, every field required, strings nonblank. `CriterionContent` is `{id,text}` only (`internal/planbrief/typed_content.go:56`), `ContentVersion = 2`. The proof method reaches the frozen story only as an architecture constraint `"Proof method AC-…: …"` (`internal/planbrief/plan_workflow.go:840`). Adding a field breaks decoding of stored stories unless the version is bumped.

**F-05 Validate's marker rule.** `RequiresExecution` (`internal/planbrief/acceptance.go:32`): only an explicit `(Manual)` exempts a criterion; for typed stories it reads the typed `text` (`internal/turn/typed_criteria.go:63`).

**F-06 An ask carries no private notes.** Graph Plan ask = incomplete + reason + questions + `payload.plan` with neither branch (`internal/agentresult/plan_graph.go:192–202`; plan-evidence node-result "ask-acceptance" example has `"payload": {"plan": {}}`). So the cards answered so far survive between runs only in the published comments. Inference: each card ask must repeat a short "agreed so far" list so the next run does not depend on a possibly cut history note. Plan should verify what the acceptance agent's prompt receives on return.

**F-07 Rendering today.** Draft review: `internal/report/plan_draft.go:335–337` prints `- [ ] AC-00x: text`. Frozen typed story: `internal/report/typed_story.go:79–82`, same. Body is capped (`planBodyLimit`, `plan_draft.go:26`) and long cells get cut (`typed_story.go:42–56`); 3–4 cards of ~120 words should fit, but Plan should check the cut rules apply to the new section.

**F-08 Batching and counts in role text.** `plan/plan-acceptance.md:30` "Ask everything in one response"; `:62` one-sentence format; `:63` at most one (Auto); `:64` five to seven; `:11,77` no fourth stage. Shaping skill `plan/skills/plan-acceptance-shaping/SKILL.md:11–34` same rules and example.

**F-09 Auto cap origin.** Commit a908873a (2026-10-10, per issue); the story worker writes one end-to-end test (`implement/story-worker.md:19`), implement-result "Manual criteria" section.

**F-10 Validate guidance.** `validate/validate-acceptance.md:21–25` (reviewer judges Manual by reading; only true person/live checks stay unverified). `validate/skills/validate-report/SKILL.md` check-pass / check-fail: "say exactly what to try and what to look for" — the place to repeat the card's steps.

**F-11 Related work state.** #1547 and #1548 each have a Research branch with open owner questions; #1554 has a branch with no work yet. None has landed on main. (git branches at research time.)

## Impact analysis

- **Touched:** `teams/source/base-team/plan/plan-acceptance.md`; `plan/skills/plan-acceptance-shaping/SKILL.md` (template, order, count, example); plan-evidence node-result acceptance examples (card-shaped `proof_method`); `validate/skills/validate-report/SKILL.md`; possibly `validate/validate-acceptance.md` (read the card's "Done means" as the bar). Go: `internal/planbrief/plan_workflow.go:838–841` (stop filing proof as constraint, carry it to the render), `internal/report/typed_story.go` (new card section after criteria), `internal/report/plan_draft.go` (same in draft review). Tests for those renderers. Team releases regenerated from source as usual.
- **Depends on it:** Validate criteria parsing (F-03, F-05); owner-exception projection (`owner_exceptions.go`); Linear rendering path (`typedVisibleFor(…, linear=true)`); the story worker reads frozen criteria; Validate reviewers read the proof method today from Architecture constraints — they must read it from the new section instead.
- **Superseded:** the one-sentence + brief proof format and "ask everything in one response" for acceptance; the proof-method-as-constraint line. Old frozen stories keep their old body (K-04).
- **Data and compatibility:** no store migration (O-05). New stories get a different body layout; old ones unchanged. Typed content version stays 2. Other stack teams inherit base-team plan roles — check whether any stack overrides plan-acceptance (none found: no plan-acceptance file outside base-team under teams/source).

## Cost (from the issue, not re-measured)
3–4 owner round trips and agent runs per story instead of one. A 5-story plan ≈ 15–20 asks. q1 decides whether small stories pay this.

## Private notes for the next turn
- On return: apply q1/q2 answers to O-01 and O-09, then finish. Do not re-ask typed fields, Auto cap, env URL or ordering — settled as O-05, N-02, O-07, O-03.
