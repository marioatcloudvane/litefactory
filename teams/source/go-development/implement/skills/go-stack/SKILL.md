---
name: go-stack
description: Go test, race, timeout, format and lint rules for the checks a role runs.
---
Apply these rules together with the supplied role. This skill grants no tools or authority.

# Tests and linters

Roles that run tests and linters (story worker, sync resolver, bug fixer, Validate repair) use these rules for their scope. The repository's own Makefile, CI and project instructions win where they say more.

- While fixing, run only the tests you are working on, with `go test -run <pattern>` on that package.
- A complete package run gets a finite `-timeout` sized to the package, for example `-timeout=30m` for a package that takes 15 to 20 minutes; never `-timeout=0`.
- Each complete package run uses `-race`, except the packages the repository's own rules run without it because their race runs take far too long; Validate covers those. Never run the same package with and without `-race` at the same time.
- Format and lint the packages you changed with the repository's tools, usually `gofmt` and `golangci-lint run` on those packages. When `golangci-lint` is not on `PATH`, use the repository's lint target (for example `make lint`), which may run the pinned linter through `go run`; a missing binary is no reason to skip lint.
- The agent sandbox refuses to create Unix sockets, so a test that binds one fails with `operation not permitted` or `cannot create socket` there. That failure is the sandbox, not your change. Name each test or package that could not run for that reason in your report, and never count it as passed.
- Never run the repository's full check or full suite yourself: not `make check`, not `go test ./...` over the whole module, not a CI script, not a Docker image build of the project. Run only the tests of the packages in scope, with `go test` and a finite `-timeout`. Validate runs the full check once, after you finish.
- Duplicate-code check (report only, never a gate): on the packages you changed, look for new duplicates with the `dupl` linter, for example `golangci-lint run --enable-only dupl --new-from-merge-base=origin/main` on those packages, or `go run` the pinned linter when the binary is missing. Reuse the existing code for each new duplicate you find, or name it and the reason in your report. Do not clean up old duplicates.
