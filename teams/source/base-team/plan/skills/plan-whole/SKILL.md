---
name: plan-whole
description: Shape one small, complete plan (all stories, each with user story, technical approach and acceptance criteria) for a single owner approval.
requires: [plan-evidence]
---
# One plan

The owner approves the whole plan once, so it must be complete and small.

Start from the owner's words in the parent thread and the research ledger. Write
down each thing the owner asked for. That list is the plan's scope: every story,
architecture decision, criterion and task cites one of those items or a hard need
(security, data loss, correctness of the requested path). Anything else is a
proposal: list it in the comment under "Optional, default cut" and leave it out.

Stories: one story for small work, rarely more than three. Split only when a part
can be built and checked on its own, or something must be built first. Keys are
`story-001`, `story-002`, … in build order; `dependencies.story_keys` names only
earlier keys of this plan whose built result the story uses. Stories built side by
side must not edit the same shared place (one command list, one schema, one config
file); make the later one depend on the earlier one instead.

Each story draft:
- user story: actor, want, benefit in the owner's language; problem in one line.
- in_scope quotes or restates what the owner asked for; not_in_scope says where it stops.
- architecture.general: the few decisions that matter, reuse first. No option lists.
- criteria: three or four, ids `AC-001`, `AC-002`, …, each observable, with a proof method.
  Mark (Auto) every criterion a planned test can prove: its text ends with `(Auto)`
  and its proof_method starts with `(Auto)` and says how (integration, e2e or
  Playwright through the UI). Mark the rest (Manual). The test manager's entries
  name the criteria they cover.
- tasks: about four, ids `T-001`, …, each naming its criterion ids and an authorized owner role.
- no questions inside the draft.

Test plan: you do not write it. Right after you, the test manager adds a
`tests` list to each story and the parent `test_plan`, without
changing your stories. The owner approves both with the same `/approve`.

Revisions: when the owner replies, return the complete plan again with their change
folded in. Keep settled stories as they were so the owner sees only what changed. The test
manager then writes a new test plan for the revised plan.
