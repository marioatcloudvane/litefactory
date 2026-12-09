# Playwright tests (repositories with a screen)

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

## .NET specifics

- Use `Microsoft.Playwright` with the repository's test framework (`Microsoft.Playwright.NUnit` or `Microsoft.Playwright.Xunit`). Read the base URL from `Environment.GetEnvironmentVariable("TEST_BASE_URL")` and set it as the context's `BaseURL`.
- Declare the named state with the repository's convention for its tests (the one the test engineer set up in the setup and adoption task), and name the test after its test plan id (`TP-010` becomes `Test_TP_010_<WhatItProves>`).
- Screenshots: take them with `Animations = ScreenshotAnimations.Disabled` and `Mask` for dynamic content, at viewport 1280 px and 390 px width, and compare them with the committed baselines using the repository's image comparison, or a small helper next to the tests when it has none.
- Accessibility: inject axe-core, for example with `Deque.AxeCore.Playwright` (`await page.RunAxe()`), failing on violations with impact `serious` or `critical`.
- Console: subscribe to `page.Console` for `error` messages and `page.PageError`.
- Package references belong in the project files, which are product files: when `Microsoft.Playwright` or the axe package is missing, the test engineer says so in its result instead of adding it.
