# Bug #1540 evidence

Synthetic reproduction based on the reported MAR-145 table-cell mermaid fragment; no production service was contacted.

Red and green command:

```sh
go test -race -timeout=2m ./internal/linear -run 'TestContentEquivalentStoryTableDiagramBreaks|TestUpdateContentNormalizedReadback'
```

Before the production edit, both the comparison test and UpdateContent/table_diagram_breaks failed. The latter returned `ticket: update content: conflict: content readback differs`. Full output: red.log.

After the edit, the same command passed (green.log). The client test verifies exactly one mutation and preservation of the provider body and revision. Changed diagram text still produces a conflict; removed breaks, removed lines, metadata edits, standalone fences, unmanaged content and non-table prose remain distinct.

The scoped content and client tests passed with race detection and a three-minute timeout; scoped-tests.log records the exact command and output. `make lint PKGS='./internal/linear'` exited 0 with `0 issues.`; it also emitted sandbox warnings about persisting its cache. `gofmt -l` on all three changed Go files and `git diff --check` produced no output.

Cause: comparableContent recognized existing HTML break spellings but left the numeric newline untouched. The five-line production change canonicalizes it only in managed story table rows outside standalone fences and metadata. Raw line separators are not globally collapsed: they delimit Markdown rows and paragraphs. No writer, retry, revision or conflict-policy changes.

Call-site inspection found UpdateContent, creation correlation, reply confirmation and TicketPlanBridge.PlanContentEquivalent already share ContentEquivalent; no duplicate implementation needs a fix.

The full repository suite is left to Validate as required. No live Linear validation or daemon deployment was performed. Existing holds were not modified.
