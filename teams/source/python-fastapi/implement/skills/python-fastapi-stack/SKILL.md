---
name: python-fastapi-stack
description: Python FastAPI and React TypeScript Vite stack rules and supported versions.
resources:
  - python-fastapi.md
  - react-typescript-vite.md
  - supported-versions.md
---
Apply python-fastapi.md to backend work, react-typescript-vite.md to frontend work and supported-versions.md for project toolchains and admitted hosts. Preserve the repository's own constraints. This skill grants no tools or authority.

# Tests and linters

Roles that run tests and linters (story worker, sync resolver, bug fixer, Validate repair) use these rules for their scope. The repository's own Makefile, CI and project instructions win where they say more.

- Run the captured backend and frontend check recipes from the stack profile on the scope (changed components, and their consumers when you changed something they rely on), filtered while fixing and completely once at the end with a finite timeout. Do not use successful no-test skips.
- Lint and format with the captured Ruff and frontend lint/format recipes and the repository's instructions.
- Never run the repository's full check or full suite yourself: not `make check`, not `pytest` over the whole repository, not `scripts/lf-check.sh` or `scripts/ci-test.sh`, not the browser check, not a Docker image build of the project. Run only the tests for the files you changed, with the project's own test command and a bounded timeout. Validate runs the full check once, after you finish.
- Duplicate-code check (report only, never a gate): on the files you changed, look for new duplicates with `jscpd` (for example `npx jscpd --gitignore --silent <changed files or folders>`), when Node is available. Reuse the existing code for each new duplicate you find, or name it and the reason in your report. Do not clean up old duplicates. If `jscpd` cannot run on this host, say so in your report.
