# Validate

Validate checks the finished work of a managed issue, lightly, and lets you
ship it. The tracker issue (GitHub or Linear) and its approved stories are the
source of truth.

## What runs

Comment `/validate` (bare or with text) once Implement has merged every story.

1. **Tests.** The project's test suite (the full phase of its check recipe)
   runs once on the feature branch head, pinned when you commented. A passed
   suite of the same commit is reused.
2. **One review.** One read-only reviewer (role `validate-reviewer`) reads that
   commit and judges every acceptance criterion of every story, plus one code
   review per story. It cites passing test commands as proof; what needs a
   person is marked as your check. It reads the standards for
   `validate-reviewer` and those still addressed to the retired reviewer roles
   (`validate-architecture`, `validate-acceptance`, `validate-code`).
3. **One report.** The factory writes one short comment and edits it in place:
   green or red, the failing commands with the end of their output, one line
   per criterion (met / not met / needs your check), the code review in one
   line, and at most one next step.

A failing suite is reported, never repaired inside Validate.

The flow lives only in `teams/source/base-team/validate/validate.dot`.

## Your replies

No command needs a report revision or a digest; it applies to the run that is
waiting now.

| Reply | Effect |
|---|---|
| `ship` or `/validate-ship [-- note]` | Pushes the tested commit, opens or finds its pull request, merges it and closes the issues. You decide; open findings do not block it. A failed step stops the ship; `ship` again continues from that step. |
| `/validate-implement [what to change]` | Sends the work back to Implement on the same feature branch with the findings, the failing tests and your text. Validate runs again on the new head. |
| `/validate-check <criterion> pass\|fail [-- note]` | Records your own check of a criterion (`AC-002` or `story-001:AC-002`). |
| `/validate-push`, `/validate-merge`, `/validate-close` | The single delivery steps, if you want them one by one. |
| `/return <text>` | Like `/validate-implement` with required text. |
| any other plain comment | A question: one read-only agent (role `validate-answer`) answers it from the report and the tested commit, posted with the next wait. Advice only; it records and permits nothing. |

## What protects you

- Only the tested commit is delivered: when the branch moved after the test,
  every delivery step refuses and asks for `/validate` on the new head. The
  push never forces and only moves the branch from the head it read.
- Only the owner (the code approver for delivery, the ticket approver for
  checks when separate project approvers are on) can give these replies.
- Reviewer text and test output are redacted before they are posted.
- The reviewer returns its result through the communication tools of the
  result protocol; terminal text is never read as a result.

## Reports from the earlier Validate

A report written by the earlier Validate flow (repair rounds, three
reviewers, revisions) no longer takes commands. Comment `/validate`: it ends
the waiting run and runs the current flow on the same commit.
