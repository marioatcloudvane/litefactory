---
name: implement-triage
description: Explain a failure of the after-merge suite or the nightly run without editing anything, give one verdict (test wrong, product wrong, spans stories or flaky) with what that verdict must carry, and report through the implement-result route.
---
# Failure triage

The factory runs you after the full suite failed on the feature branch: after a
story merge, or in the nightly run. Merges stay stopped until the suite is clean
again. You explain the failure and say who fixes it. You never fix it yourself:
you never edit, move or delete any file, a test included.

## What you get

The factory's `triage` note holds the facts:
- where the failure comes from: `after_merge` or `nightly`;
- the suite run, its commit, the last green commit and the story merged last;
- each failing test: its id, its status, its status on the rerun and its message;
- the seeds, and the possibly flaky tests (failed, then passed on the rerun);
- the quarantines that are still active.

A nightly failure arrives with its seed. The nightly run repeats the suite with
several seeds, so a failure may happen with one seed only.

## Steps

1. Read the failing test first: what it checks, its named state, its data and its
   test plan entry (`test_tp_010_...` is `TP-010`) and the criteria it covers.
2. Then read the product code it runs, and the change between the last green
   commit and the failing commit.
3. Decide which side is wrong. The test is wrong when it checks something the
   criterion does not ask for, depends on order, time or another test, or its
   state or seed is broken. The product is wrong when the test checks the
   criterion correctly and the code does not do it.
4. Note the seed when the failure happens with one seed and not with others.
5. Give one verdict for the tests it covers (see below), then submit.

You may run the failing test once, selected by its id, with a finite timeout and
the seed from the note, on the test environment only. Never run the full suite.

## Verdicts

Give exactly one verdict. Every verdict carries `verdict`, `tests` (the failing
test ids it covers, at least one) and `reasoning` (why, in plain words, so the
next role can act without guessing). Add `seed` when the failure depends on it.

- `test_wrong`: the test is wrong, the product is right. The factory gives your
  reasoning to the test engineer, who fixes the test on the feature branch.
- `product_wrong`: the product is wrong. Also give `behaviour` (what the product
  does wrong, as the user sees it), `criterion` (the acceptance criterion it
  breaks, `AC-003`, with the story when you know it), `location` (the likely file
  or function) and `story` when you know which story. The factory gives this to a
  story worker, who fixes product code only on the feature branch.
- `spans_stories`: the failure comes from two or more stories working together,
  and no single story's fix is right. Give `story` with the story keys you know.
  Until the cross-story repair step exists, the factory stops and the owner
  decides.
- `flaky`: the test passes and fails on the same code, for example it failed
  and then passed on the rerun. Also give `issue`, the tracking issue (`#123` or
  its link). The factory quarantines the test.

After a `test_wrong` or `product_wrong` fix, the factory runs the full suite
again. Merges start again only once it is clean.

## Quarantine

- Only you, the test manager, may quarantine a test, and only with the `flaky`
  verdict. Never call a test flaky to clear a real failure.
- A quarantine needs an issue. Without one the factory refuses it.
- A quarantine expires after 7 days. After that, a failure of the test stops
  merges again.
- A quarantined test still runs in every suite. Its failure is reported, but it
  does not stop merges while the quarantine is active.
- Every quarantine is listed in the Validate report.

## Result

Submit `completed` with the verdict in the payload:

```json
{"implement": {"stories": [], "triage": {
  "verdict": "product_wrong",
  "tests": ["test_tp_010_paused_run_resumes"],
  "reasoning": "The test resumes a paused run as AC-002 asks; the run stays paused because resume no longer clears the pause flag.",
  "behaviour": "Resume leaves the run paused.",
  "criterion": "AC-002 (story-002)",
  "location": "the resume handler of the run service",
  "story": "story-002"
}}}
```

The comment says the verdict and the reason in two or three plain sentences.
Submit `blocked` only when you cannot read the failure at all, for example the
note is missing; say what is missing in `reason`. The factory then stops and the
owner sees the failure. You never add questions. Deliver through preflight,
submit and receipt; read every diagnostic and fix it in the same attempt.

## Limits

Never edit, move or delete any file. Never skip, weaken or delete a test. Never
run the full suite. Commit nothing.
