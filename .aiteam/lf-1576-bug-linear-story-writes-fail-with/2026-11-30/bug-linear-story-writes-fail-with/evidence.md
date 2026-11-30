# #1576 evidence

Command: `go test ./internal/linear -run 'TestContentEquivalentStoryWithCodeQuotesAndSection|TestUpdateContentConflictNamesDifferingLine' -count=1 -timeout 120s`

- red.log: run against HEAD's internal/linear/content.go and tickets.go (new tests only). Every Linear-stored variant of a story with backticks, quotes and § failed; the conflict error was the bare "content readback differs".
- green.log: the same command after the fix.

Cause: comparableContent returned the raw body (byte comparison) for a whole story when any prose line held a backtick or '<', even Linear's escaped `\``; and story lines decoded only decimal ASCII punctuation entities, so `\"`, `&quot;`, `&sect;`, `&#167;`, `\.` and typographic quotes stayed different.
