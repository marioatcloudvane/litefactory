# Validation and delivery

[Documentation](../README.md) · [Using the factory](README.md)

Validate checks the finished work and helps you ship it. Building, checking, pushing, merging and closing are separate results, and each remote step needs your own command.

```text
/validate Check the finished stories against their acceptance criteria.
```

Validate also starts by itself after Implement has merged every story if `validate.auto_start` is on (it is off by default; see the [configuration reference](../configuration/config-yaml.md)).

## What Validate does

1. **Suite.** It runs the repository's full test phase once on the feature head. The commands come from `.litefactory/bug-checks.yaml` in that commit (see [Bug checks](../bug-checks.md)). With no valid recipe the suite is blocked, not passed. A failing suite is reported, never repaired inside Validate.
2. **Review.** One read-only reviewer checks every acceptance criterion and the code of that commit. A criterion counts as met only when a passed suite command or the code itself backs it; what needs a person is shown as your check.
3. **Report.** One short comment, updated in place: green or red, the failing commands, one line per criterion and one next step.

## Your replies

- `ship` (or `/validate-ship`) pushes the tested commit, opens its pull request, merges it and closes the issues. It is your call; open findings do not block it. A failed step stops the ship; `ship` again continues from there.
- `/validate-implement [what to change]` sends the findings and failing tests back to Implement on the same branch; Validate runs again on the new head.
- `/validate-check <criterion> pass|fail [-- note]` records your own check.
- `/validate-push`, `/validate-merge` and `/validate-close` are the single steps.
- Any other plain comment is a question: one read-only agent answers it from the report and the tested commit. The answer is advice; it decides nothing.

No reply needs a revision or a digest. A reply from someone else changes nothing. If the branch moved after the test, delivery is refused until `/validate` tested the new head. Validate counts as delivered only after the merge and the close both succeeded.

## Older managed features

Features admitted before the graph workflows keep their own controls: `/deliver <generation>` prepares a pull request proposal, `/merge <generation> <digest> <PR> <head-SHA> main` approves that exact PR and head, `/followup <generation> <sha256> linked|attach` approves a follow-up issue and `/waive <generation> <selectors> -- <reason>` records a reasoned exception. A waiver keeps the failed or unverified finding visible; it does not fake a passing test or approve a merge. Their syntax is in [owner commands](owner-commands.md#scheduling-conflicts-and-delivery).

## If you are blocked

Work out which part is missing: the suite, a review, a manual check, an open finding, the push, the pull request or the remote confirmation. The report names it. Then see [workflow](workflow.md), [Validate](../workflow/validate.md) and [recovery](../operations/recovery.md).
