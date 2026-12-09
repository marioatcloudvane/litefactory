# Playwright tests (repositories with a screen)

Use this only where the app serves pages (FastAPI templates or a frontend the app serves). An API-only repository has no Playwright tests.

When: a test plan entry of kind `playwright`, or any story that touches a screen. The test engineer writes these tests; story workers make them green and never change them.

## Same environment as the integration tests

- The test declares its named state like the integration tests do. It gets its copy from the same environment pool, through the same descriptor: the app address from `TEST_BASE_URL`, the database copy from `TEST_DATABASE_URL`, and the `LF_TESTENV_*` variables.
- Never hard-code a URL, and never point a test at a shared or production database. When `TEST_BASE_URL` is missing, do not invent one: say so in your result.
- Each worker process gets its own copy. A test must not depend on data another process writes; create its own data or use what the state's seed provides.

## Design checks every Playwright test covers

1. The user flow of the criterion, through the real UI.
2. Screenshot comparison of the key screens at fixed viewports, desktop 1280 px wide and mobile 390 px wide, against committed baselines. Keep rendering stable: fixed viewport, animations off, dynamic content (times, ids, avatars) masked.
3. Layout guards: no horizontal overflow (the page's scroll width is not larger than the viewport), and the primary controls of the flow are visible and not overlapped by another element.
4. An axe accessibility scan of each key screen with no serious or critical violation.
5. No browser console errors and no page errors during the flow: collect them from the start of the test and check the list at the end.

Each failure message names its design check (for example `layout guard: horizontal overflow on /orders at 390px`), so a red result says which check broke.

## Baselines

Screenshot baselines are test files and live next to the test. Creating or updating them is test-engineer work, reviewed like code. A story worker never rewrites a baseline to make a test pass; when a baseline looks wrong, it says so in its result.

## Python specifics

- Use pytest with Playwright for Python (`pytest-playwright`, the `page` fixture). Declare the state with `@pytest.mark.state("initialized")` exactly like the integration tests; the conftest hook (conftest-template.md) sets `TEST_BASE_URL` and `TEST_DATABASE_URL` for each process. Read the address with `os.environ["TEST_BASE_URL"]` and navigate from there.
- Name the test after its test plan id: `TP-010` becomes `def test_tp_010_<what it proves>`.
- Screenshots: `page.screenshot(animations="disabled", mask=[...])` at `page.set_viewport_size({"width": 1280, ...})` and `{"width": 390, ...}`, compared with the committed baselines using the repository's image comparison, or a small helper in `tests` when it has none.
- Accessibility: inject axe-core (for example with `axe-playwright-python` or by adding `axe.min.js` with `page.add_script_tag`) and fail on violations with impact `serious` or `critical`.
- Console: listen with `page.on("console", ...)` for `error` messages and `page.on("pageerror", ...)`.
- `pytest-playwright` and the axe package belong in the test dependencies, which are product files: when one is missing, the test engineer says so in its result instead of adding it.
