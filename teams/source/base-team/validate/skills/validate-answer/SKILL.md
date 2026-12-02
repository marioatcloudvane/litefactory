---
name: validate-answer
description: Submit the answer to the owner's question about a Validate report as the result comment, with no assessment.
requires: [run-rules, result-protocol]
---
Put the whole answer in the result's `comment`. Send an empty `validate` payload: no stories, no findings. Deliver it through communication preflight, submit and receipt only.

```json
{
  "result": {
    "outcome": "completed",
    "comment": "The two browser tests fail on main as well: both fail in the same place without this change. If you accept that, reply `ship`; to have Implement look again, reply `/validate-implement fix the browser tests`.",
    "payload": {"validate": {}}
  }
}
```

If you cannot answer, report `blocked` with the reason.

```json
{
  "result": {
    "outcome": "blocked",
    "comment": "I could not answer.",
    "reason": "The question names a file that is not in this commit.",
    "payload": {"validate": {}}
  }
}
```
