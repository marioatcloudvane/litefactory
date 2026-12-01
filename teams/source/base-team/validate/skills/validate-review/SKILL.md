---
name: validate-review
description: Submit one Validate reviewer's findings for the tested commit, each with its evidence, as satisfied, unmet or unverified.
requires: [run-rules, result-protocol]
resources:
  - node-result.md
  - retained-contract.md
---
Review the one commit you were given, then report one finding for each thing your role must cover. Read [node result](node-result.md) before you submit: it carries the worked result. When the prompt carries a managed read-only Validate contract, read [retained contract](retained-contract.md). Deliver the validated result through communication preflight, submit and receipt only, never as printed JSON; do not publish directly.

Use only check IDs from the supplied evidence list; only a passed command proves
anything. A failed command stays failed and proves nothing. Judge what you can by
reading the tested code. Never write that anything is accepted or approved;
findings are recorded, not decided.

For an unmet or unverified finding, start the first evidence entry with one plain
sentence naming the problem: what goes wrong, and where, or for an owner check,
exactly what the owner should try. Keep check IDs in `check_ids`, not in the prose.
