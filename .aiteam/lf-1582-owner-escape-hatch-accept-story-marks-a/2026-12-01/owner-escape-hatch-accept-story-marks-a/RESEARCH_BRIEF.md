# Research brief — #1582 Owner escape hatch: `/accept-story`

Request: give the owner one command that moves a **parked** graph-Implement story to **merged** when its code is already on the feature branch, records the exception, and lets `/validate` start normally. Source: issue #1582 (owner-written). Base commit read: `6421261f`.

## Outcome ledger

### S-01 mode=feature, size=medium — new owner command on the graph Implement ledger, plus an audit record, a coordinator wake-up and one Validate report line; no new workflow (agent's call)

### O-01 The owner can post `/accept-story <story-key> [<commit>] -- <reason>` on the parent issue (owner said: issue #1582 "Proposal")
Syntax: command token, story key (e.g. `story-005`), optional full or abbreviated commit, then ` -- ` and a non-empty reason (≤ 4096 bytes, same bound as `/waive`). The reason is stored verbatim. Works on GitHub and Linear parents alike, because owner commands are forge-neutral. (agent's call on exact syntax and bound)

### O-02 The factory checks every precondition and refuses with one plain reply that names the failed one (owner said: issue #1582 "Preconditions")
Checks, in this order, each with its own refusal text:
1. Author is the owner (numeric identity, same test as every owner command).
2. The parent has a graph Implement ledger for the current generation and the key names a story in it.
3. That story's state is `parked` (not waiting, running, done or merged).
4. The commit is on the feature branch: by default the story branch head; if the owner names a commit, that commit. In both cases it must be an ancestor of (or equal to) the current feature-branch head on the remote.
5. A reason is present.
A refusal changes nothing.

### O-03 On success the story moves to `merged` with the checked commit recorded (owner said: issue #1582 "Effect")
The ledger row's `merge_commit` holds the commit that passed check 4. This needs one new allowed ledger move, `parked → merged`, usable only by this command. (agent's call on mechanism)

### O-04 A durable owner-acceptance audit record is kept (owner said: issue #1582 "Effect")
Fields: parent, generation, story key, owner identity, source comment ID, time, reason (verbatim), commit, whether the commit was the story branch head or an owner-named commit, and the fixed statement that factory engineering evidence for this story is missing. One record per source comment: replaying the same comment does nothing twice; an edited comment is ignored with one reply, as `/waive` already does. (agent's call on replay/edit rules, copied from `/waive`)

### O-05 The factory replies once on the parent issue confirming the acceptance (agent's call)
The reply names the story, the commit, the reason, and says Validate still runs in full and will show this acceptance.

### O-06 Implement finishes without another owner comment once no story is left parked (owner said: issue #1582 "Implement completes once all stories are delivered")
After acceptance the factory wakes the Implement coordinator itself; it goes through merge → ready → hand-off → any-parked = false → final sync → finished report. If other stories are still parked, it asks the owner again as today. Validate's entry gate then opens because the coordinator instance succeeded and every story is merged. (agent's call: no extra `/implement` needed)

### O-07 The Implement finished report and the Validate report both list the story as "accepted by owner without factory evidence" (owner said: issue #1582 "The Validate report lists the story…")
Validate report: the story's row (or a line under the story table) carries that label, the commit and a link to the owner's comment. Implement's hand-off/finished report shows the same label instead of "Merged". (agent's call to add it to the Implement report too)

### O-08 Validate itself is unchanged in what it checks (owner said: issue #1582 "Not in scope: Skipping Validate")
Validate still runs the full suite and all reviewers on the feature head; the accepted story is reviewed like any other.

### O-09 Done-when tests exist (owner said: issue #1582 "Done when")
On a test feature with a parked story whose code is on the feature branch: acceptance marks it merged and records the audit entry; `/validate` starts; the Validate report shows the owner acceptance; refusals for a non-owner grantee, a non-parked story, and code not on the feature branch; replay of the same comment changes nothing.

### O-10 The owner command guide documents `/accept-story` (agent's call)
In the owner-commands guide beside `/waive`, with a one-line note that `/waive` stays for the legacy separated workflow.

### N-01 Accepting a story whose code is not on the feature branch (owner said: issue #1582 "Not in scope")
### N-02 Skipping or shortening Validate (owner said: issue #1582 "Not in scope")
### N-03 Changing how story evidence is normally captured or fixing the routing/hand-back bugs — that is #1546 (owner said: issue #1582 "Not in scope")
### N-04 Accepting stories in any state other than `parked` (waiting, running, done, merged) (agent's call)
### N-05 Bulk acceptance (`all`, several keys in one comment); one story per comment (agent's call — keeps the audit exact)
### N-06 Extending `/waive` or the legacy separated workflow; `/accept-story` is for graph Implement only (agent's call)
### N-07 Fabricating engineering evidence for the story; the record says it is missing (agent's call)
### N-08 Merging anything: the factory only checks ancestry, it never pushes or merges for this command (agent's call)

### K-01 Non-owners stay silent unless they hold an access grant (agent's call)
The factory never answers strangers. A grantee whose gate allowed the comment gets one refusal ("only the owner can accept a story"); grantees can never accept a story.
### K-02 `/waive` and its legacy separated-workflow behaviour are unchanged (agent's call)
### K-03 All existing ledger moves and their guards stay as they are; the new `parked → merged` move is reachable only through this command (agent's call)
### K-04 The Validate entry gate rule is unchanged: coordinator succeeded and every approved story merged (agent's call)
### K-05 Ordinary owner replies that resume parked stories work as today (agent's call)

## Findings (observed unless marked)

- **Ledger states and moves.** Implement story states are waiting/running/done/merged/parked. Allowed moves have no way from parked to merged; parked can only go back to waiting. [store/implement_stories.go L122](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/store/implement_stories.go#L122) Merging requires a commit; parking requires a reason. [L210-L232](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/store/implement_stories.go#L210-L232)
- **Validate gate.** Validate opens only when the latest Implement coordinator instance succeeded and every approved, not-yet-complete story is merged; a parked story produces "Implement is waiting for you: some stories are parked." [validate_admission.go L109-L160](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/validate_admission.go#L109-L160) This is exactly the MAR-139 refusal.
- **Why the owner had no way out.** `/waive` refuses unless the feature uses the legacy separated workflow. [owner_exceptions.go L116](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/owner_exceptions.go#L116) (The issue cites L213; on this commit the relevant refusal is at L116 — inferred that lines moved.) An ordinary owner reply only moves parked → waiting, which restarts the worker. [implement_graph.go L297-L343](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/implement_graph.go#L297-L343) Validate's own guidance text even says "no owner reply can mark them merged". [validate_implement_guidance.go](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/validate_implement_guidance.go#L66)
- **Coordinator path.** When any story is parked the coordinator asks the owner and rests at the `waiting` terminal; when none is parked it runs the final sync and the finished report. [implement.dot L106-L122](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/teams/source/base-team/implement/implement.dot#L106-L122) A wake-up after acceptance therefore finishes Implement if nothing else is parked. Inferred: the wake-up must not depend on free-text reply parsing, because `earlyReply` only accepts free text, not commands. [implement_graph.go L403](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/implement_graph.go#L403)
- **Command routing.** Owner commands like `/waive` are dispatched by name in the daemon tick before run spawning. [daemon/tick.go L2622](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/daemon/tick.go#L2622) `ParseCommand` would today classify `/accept-story` as unknown. [command.go L236](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/command.go#L236)
- **Owner identity and silence.** Owner test: numeric owner ID, not the bot, no factory marker. [access_admission.go L48](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/daemon/access_admission.go#L48) Non-owners without a grant are kept silent by design. [daemon.go L194](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/daemon/daemon.go#L194)
- **Ancestry check exists.** `Worktree.IsAncestor`. [git/merge.go L511](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/git/merge.go#L511)
- **Validate report.** One row per assessed story is built in `validateStoryRows`; the new label fits there. [validate_report.go L282](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/validate_report.go#L282) Graph Validate runs its own suite and reviewers on the head; it does not need per-story Implement evidence to start (observed in validate_outcome.go joined-story build; reviewers' missing parts show as "unverified").
- **Pattern to copy.** `/waive`: owner-only, idempotent per comment, edited comment ignored with one reply, durable record before any remote effect, acknowledgement built from the record. [owner_exceptions.go L81-L178](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/turn/owner_exceptions.go#L81-L178)
- **Related:** #1546 fixes the evidence hand-off bugs that caused MAR-139; this issue is the escape hatch for the next such defect.

## Impact analysis

- **Touched:** command parsing (new token), daemon comment dispatch, a new turn-level handler, the Implement ledger store (one new move + audit table/migration), Implement coordinator wake-up, Implement hand-off/finished report text, Validate report rendering, owner-commands guide, tests in turn/store/daemon. Team graphs: none expected (agent's call: coordinator path already handles "nothing parked").
- **Depends on it:** Validate entry gate (reads merged state), status/overview views that count states (factory task_status reads parked/merged — they will show the story as merged; owner inbox "parked" entries disappear). Owner inbox organizer reads parked kind. [messaging/owner_inbox_organizer.go](https://github.com/marioatcloudvane/litefactory/blob/6421261f2020945b3ec960d513badc13c48545d0/internal/messaging/owner_inbox_organizer.go#L43)
- **Superseded:** none. Manual "ship outside the factory" stops being necessary; nothing to retire.
- **Data and compatibility:** one additive store migration for the audit record; existing ledgers untouched. Existing installs see the command only after upgrade. No team release needed unless the reports' text lives in team assets (Plan to confirm).

## Assumptions
See RESEARCH_QUESTIONS.md: all three items there are `assumed` with my recommendation.
