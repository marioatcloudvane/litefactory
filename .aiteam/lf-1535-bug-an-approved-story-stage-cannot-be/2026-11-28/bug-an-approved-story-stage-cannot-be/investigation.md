# Issue 1535 investigation

Base: 03dac21fa599b73bbdcb722b9fc56ad2f16460dd. No production code changed.

The adjacent test source was temporarily installed as internal/turn/plan_intent_reopen_repro_test.go. It is retained as text so this unresolved expectation does not add a failing test to the regular suite. Copy it back to that location to rerun.

## Failing reproduction

Command: `go test ./internal/turn -run '^TestPlanIntentReplyReopensApprovedStory1535$' -count=1 -timeout=2m`

Exit 1. The fixture creates a story and approves its story stage through the existing graph fixture. All three owner-reply variants then fail at selection:

```
intent-change reply selected "technical" stage, want story
intent-change reply selected "technical" stage, want story
intent-change reply selected "technical" stage, want story
FAIL github.com/cloudvane/litefactory/internal/turn 1.826s
```

## Passing diagnostic, not a fix

Command: `go test ./internal/turn -run '^TestPlanTechnicalIntentUpdateReopensStory1535$' -count=1 -timeout=2m`

Exit 0:

```
ok github.com/cloudvane/litefactory/internal/turn 1.918s
```

On unchanged production code, a synthetic technical agent explicitly submits changed_sections including intent with the revised problem. The ordinary graph path updates the draft, clears story approval and opens a story-stage review. This demonstrates that a technical binding does not prohibit intent updates. It does not establish that a real model follows that path.

## Cause and decision

internal/turn/plan_graph_pick.go selectDiscussion binds replies to item.Stage without inspecting their requested stage. internal/graphexec/plan_story.go PlanSectionFaults permits intent updates during technical and acceptance stages. internal/planbrief/plan_workflow.go PutCandidate detects changed story content and invalidates from the story stage. Thus the docs describe content invalidation that exists, but there is no explicit comment-to-earlier-stage route.

History: 98c9410802c22ff99cc75af46cd5132e5fc25d50 intentionally removed chat/MCP revise_task and direct issue-body readback. Those are not current recovery routes. Parent replan applies to locked plans, not this stage selection.

Recommend designing an explicit owner reopen command with a named story and stage, retaining draft content and using existing approval invalidation. Alternative: clarify technical/acceptance guidance to submit owner-requested intent edits through the existing update contract, reopening review after publication. The former gives deterministic stage selection; the latter retains model-dependent behavior. Adding a command or new natural-language routing policy exceeds the small-fix boundary of this Bug role, so the owner must choose.

No fix or post-fix green run exists. No production service or database was tested. MAR-140 remote comments/candidates were not independently retrieved; the reproduction uses the supplied report and local synthetic fixtures. No package implementation remains changed, so package-wide tests and lint were not run. gofmt was applied to the saved test source. Full repository checks were not run, as required.
