---
name: dotnet-web-engineering
description: .NET Blazor repository engineering and workflow obligations.
resources:
  - engineering.md
  - workflow.md
  - playwright.md
---
Apply engineering.md and workflow.md together with the supplied role and the captured Blazor skill. This skill grants no tools or authority.

# Tests and linters

Roles that run tests and linters (story worker, sync resolver, bug fixer, Validate repair) use these rules for their scope. The repository's own Makefile, CI and project instructions win where they say more.

- Run each test project in the scope with the captured .NET recipe, filtered while fixing and completely once at the end with a finite timeout, keeping the repository's runner and configuration. Do not add Go race flags or assume this repository is litefactory.
- Lint and format as the repository's CI and project instructions name it, using the captured .NET build and format recipes.
- Never run the repository's full check or full suite yourself: not `make check`, not `dotnet test` on the whole solution, not a CI script, not a browser check, not a Docker image build of the project. Run only the test projects in scope, with the captured .NET test recipe and a bounded timeout. Validate runs the full check once, after you finish.
- Duplicate-code check (report only, never a gate): on the files you changed, look for new duplicates with `jscpd` (for example `npx jscpd --gitignore --silent <changed files or folders>`), when Node is available. Reuse the existing code for each new duplicate you find, or name it and the reason in your report. Do not clean up old duplicates. If `jscpd` cannot run on this host, say so in your report.

# Playwright tests (repositories with a screen)

The test engineer writes a Playwright test for every test plan entry of kind `playwright` and for any story that touches a screen, as playwright.md describes: same named state, environment pool and descriptor as the integration tests (`TEST_BASE_URL`, `TEST_DATABASE_URL`), and the design checks (user flow, screenshots at fixed viewports, layout guards, accessibility scan, console errors).
