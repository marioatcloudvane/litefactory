Retained review content is separate from an accepted application result. A bounded,
authorized rejected submission may be saved and delivered with its diagnostics and
unaccepted status; it does not satisfy this result contract, advance a workflow or
change any owner gate. Correct the submission and use a new request identity. Exact
replay must keep the original request identity and bytes, then recover its receipt.
Keep the complete authored report or plan within the input ceiling; never shorten a
plan merely to pass validation. Full retained owner output uses ordered numbered
parts linked from the short report. Delivery remains pending until every part has a
confirmed receipt. Shared contributions remain bounded at 4 MiB; Plan node results
remain bounded at 1 MiB and the legacy Plan proposal at 8 MiB. Retention and remote
delivery can fail separately; do not claim missing content was retained or delivered.

Deliver your complete result only through the shared result route: communication
preflight, correct every diagnostic, submit, then read the receipt for the same
request_id. The shared result helper's preflight, submit and receipt methods use
the same route. The accepted submission is this step's result; the factory derives
the response from it. Do not print a JSON result: terminal text is never read as a
result, so end with a short plain-language note. Read the worked results below
before submitting; replace illustrative content and keep the shape.

Never claim anything is accepted or approved, add a status of your own, or ask
the owner a question. Review findings retain their required finding statuses.

Report one entry under `stories` for every story you were given. Use the story
key and the snapshot ID exactly as given. The names you must cover depend on your
role: every criterion ID of the story under `criteria`, and exactly one `code`
entry under `reviews`.

Criteria are always `blocking`. A review is `blocking` or `advisory`. Each
finding has at least one entry of evidence. `check_ids` may hold only check IDs
from your evidence list. Executed passes and authenticated inherited passes can
prove execution requirements. A failed command proves nothing.

# completed

```json
{
  "result": {
    "outcome": "completed",
    "comment": "One criterion is proven by the passing suite; one needs a person to try it. The code is sound.",
    "payload": {
      "validate": {
        "stories": [
          {
            "story": "story-002",
            "snapshot_id": "commit-0123456789abcdef",
            "criteria": [
              {
                "name": "AC-001",
                "status": "satisfied",
                "classification": "blocking",
                "evidence": [{"summary": "The suite command that covers this behavior passed on this commit.", "check_ids": ["suite-12-0"]}]
              },
              {
                "name": "AC-002",
                "status": "unverified",
                "classification": "blocking",
                "evidence": [{"summary": "Needs a person to open the page and confirm the layout; no command proves it.", "check_ids": []}]
              }
            ],
            "reviews": [
              {
                "name": "code",
                "status": "satisfied",
                "classification": "advisory",
                "evidence": [{"summary": "Errors are handled and the new code has tests that the suite ran.", "check_ids": ["suite-12-0"]}]
              }
            ]
          }
        ]
      }
    }
  }
}
```

# blocked

You cannot review, for example the checkout is empty. Say why. Nothing is claimed.

```json
{
  "result": {
    "outcome": "blocked",
    "comment": "I could not review.",
    "reason": "The checkout holds no files, so there is nothing to read.",
    "payload": {
      "validate": {}
    }
  }
}
```
