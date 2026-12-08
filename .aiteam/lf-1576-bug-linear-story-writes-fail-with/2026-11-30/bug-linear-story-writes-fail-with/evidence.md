# #1576 evidence

Command: `go test ./internal/linear -run 'TestContentEquivalentStoryWithCodeQuotesAndSection|TestUpdateContentConflictNamesDifferingLine' -count=1 -timeout 120s`

- red.log: run against HEAD's internal/linear/content.go and tickets.go (new tests only). Every Linear-stored variant of a story with backticks, quotes and § failed; the conflict error was the bare "content readback differs".
- green.log: the same command after the fix.

Cause: comparableContent returned the raw body (byte comparison) for a whole story when any prose line held a backtick or '<', even Linear's escaped `\``; and story lines decoded only decimal ASCII punctuation entities, so `\"`, `&quot;`, `&sect;`, `&#167;`, `\.` and typographic quotes stayed different.

## Run 2 (owner log: '-' vs '*' at body line 7)

Command: `go test ./internal/linear -run 'TestContentEquivalentLinearStarListMarker|TestUpdateContentConflictQuotesCoversLine' -count=1 -timeout 120s` (plus a throwaway first-difference probe).

- red-run2.log, `== de5aecd5` (the daemon's code): reproduces the daemon log exactly. The first differing comparison line is 7, `- Covers: O-01, …` vs `* Covers: O-01, …`, and the same for the O-06 line. Inline code in a later scope item (`&#96;lock&#96;` written, `\`lock\`` stored) made the stored side fall back to a raw compare, so its `*` markers were never normalized. Without that backtick, `-`/`*`/`+` already compared equal on the old code.
- red-run2.log, `== ad5e0b63` (first fix): markers equivalent; the conflict error excerpt cut the start of the line.
- green-run2.log: all pass after the excerpt shows the whole line (up to 120 bytes).
- Narrowed after `TestPlanStoryMAR12ConflictReconciliation/ambiguous` (internal/turn) failed on the first fix: story lines now decode only the renderer's decimal punctuation entities and Linear's marker escapes (\_ \* \[ \] \` \| \< \>). Named/hex references, curly quotes and other escapes stay different again; TestScaffoldEntities is back to its original expectations.
