---
name: python-fastapi-stack
description: Python FastAPI and React TypeScript Vite stack rules and supported versions.
resources:
  - python-fastapi.md
  - react-typescript-vite.md
  - supported-versions.md
  - conftest-template.md
  - playwright.md
---
Apply python-fastapi.md to backend work, react-typescript-vite.md to frontend work and supported-versions.md for project toolchains and admitted hosts. Preserve the repository's own constraints. This skill grants no tools or authority.

# Tests and linters

Roles that run tests and linters (story worker, sync resolver, bug fixer, Validate repair) use these rules for their scope. The repository's own Makefile, CI and project instructions win where they say more.

- Run the captured backend and frontend check recipes from the stack profile on the scope (changed components, and their consumers when you changed something they rely on), filtered while fixing and completely once at the end with a finite timeout. Do not use successful no-test skips.
- Lint and format with the captured Ruff and frontend lint/format recipes and the repository's instructions.
- Never run the repository's full check or full suite yourself: not `make check`, not `pytest` over the whole repository, not `scripts/lf-check.sh` or `scripts/ci-test.sh`, not the browser check, not a Docker image build of the project. Run only the tests for the files you changed, with the project's own test command and a bounded timeout. Validate runs the full check once, after you finish.
- Duplicate-code check (report only, never a gate): on the files you changed, look for new duplicates with `jscpd` (for example `npx jscpd --gitignore --silent <changed files or folders>`), when Node is available. Reuse the existing code for each new duplicate you find, or name it and the reason in your report. Do not clean up old duplicates. If `jscpd` cannot run on this host, say so in your report.

# Test-first runs

The test engineer writes the tests, the story workers write product code only, and the factory runs the suite. These rules say which files belong to whom and how the tests run.

- Test files: `test_*.py` and `*_test.py`, frontend `*.test.*` and `*.spec.*` files, and anything in a `test`, `tests` or `__tests__` folder.
- State files: anything under `.litefactory/` (the state file `.litefactory/test-states.yaml` included), every `conftest.py`, anything in a `seeds` folder, and the compose files (`docker-compose*.yml` and `compose*.yml`, also as `.yaml`).
- Pipeline files: anything under `.github/workflows/` and `.gitlab-ci.yml`. Everything else is product code, the `Makefile`, `pyproject.toml` and the requirement files included. Story workers never change test or state files; the test engineer changes nothing else.
- Every test declares its named state with `@pytest.mark.state("initialized")`, on the test, its class or the module (`pytestmark`). The conftest template in this skill (conftest-template.md) is the hook that reads the marker and the state file; the test engineer installs it in the setup and adoption task. Before adoption a test without a declaration runs in the legacy state with a warning; after adoption it fails collection.
- A planned test carries its test plan id in its name: `TP-010` becomes `def test_tp_010_<what it proves>`.
- The factory sets these variables for the suite and the story tests. Honour them when you run tests by hand:
  - `LF_TEST_SEED`: random order with pytest-randomly, `--randomly-seed="$LF_TEST_SEED"`. Tests must pass in any order.
  - `LF_TEST_PARALLEL`: `auto` means parallel runs with pytest-xdist, `-n auto`. Tests must not share data or global state.
  - `LF_JUNIT_XML`: write JUnit XML there, `--junitxml="$LF_JUNIT_XML"`.
  - `LF_TEST_SELECT`: run only the selected tests, `-k "$LF_TEST_SELECT"` (for example `-k "tp_010 or tp_011"`). A story worker runs its planned tests this way.
- pytest-randomly and pytest-xdist must be in the repository's test dependencies. Those are product files, so the test engineer does not add them: when one is missing, it says so in its result.

# Playwright tests (repositories with a screen)

The test engineer writes a Playwright test for every test plan entry of kind `playwright` and for any story that touches a screen, where the app serves pages, as playwright.md describes: same named state, environment pool and descriptor as the integration tests (`TEST_BASE_URL`, `TEST_DATABASE_URL`), and the design checks (user flow, screenshots at fixed viewports, layout guards, accessibility scan, console errors).
