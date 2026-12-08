# Follow-up to #1567: detect and release a claimed owner reply whose run never started

## What happens
A graph owner wait can stay in state `claimed` ("continuation admitted") while no attempt
is pending or running and no dispatch follows (#1525: Bug graph instance 2261 at node `bug`
since 2026-11-15; #1535 since 2026-11-28). claimGraphReply then returns ErrGraphOwnerWait
for every later owner comment, the comment queue holds them for ever, and nothing tells the owner.

## Expected
- Find out why the claimed reply never allocated an attempt.
- Detect a claimed wait with no pending/running attempt and no live dispatch after a bound,
  report it in status and in `litefactory doctor`, and release the held comments with a reply.

## Related
#1567 lets an owner `/doctor` start ahead of a held comment; #1550 stopped the per-tick re-processing.
