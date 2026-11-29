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

## Run 0002: refreshed shipping candidate

The factory had already synchronized the branch before this attempt. HEAD was `bd49c0690a98b3a51893caf5fb3ad124cc0263d5`, a merge of current main `32490ef98265f13180aed434728dca3dc0a6b05a` (PR #1544). GitHub's main branch API confirmed that remote SHA; `git merge-base --is-ancestor 32490ef98265f13180aed434728dca3dc0a6b05a HEAD` exited 0. The fix and test code are unchanged.

Fresh regression command (passed):

```sh
go test -count=1 -race -timeout=2m ./internal/linear -run 'TestContentEquivalentStoryTableDiagramBreaks|TestUpdateContentNormalizedReadback'
```

The previous red run remains in red.log. Fresh uncached content/client checks with `-count=1 -race -timeout=3m` also passed; exact selection and output are in run-0002-scoped.log. Regression output is in run-0002-regression.log.

`GOLANGCI_LINT_CACHE=/private/tmp/lf-1540-golangci-cache make lint PKGS='./internal/linear'` exited 0 with zero issues and no cache warnings (run-0002-lint.log). The cache override uses a writable scratch directory. `gofmt -l internal/linear/content.go internal/linear/content_linebreak_test.go internal/linear/client_test.go` and `git diff --check origin/main` produced no output and exited 0.

Only evidence artifacts changed in this attempt. No new implementation, production tests, deployment or hold changes. Full-suite validation and publication remain with the factory; the candidate is not merged to main.
