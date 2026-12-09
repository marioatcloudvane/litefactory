# UI fixture

Test data for the test environment service. It is a tiny FastAPI notes app
with one Playwright test, laid out like a real python-fastapi repository.

- `.litefactory/test-states.yaml` declares one state, `initialized`. Its seed
  (`seeds/seed.py`) puts three notes, Alpha, Bravo and Charlie, into the
  database at `TEST_DATABASE_URL`, and its app (`app/main.py`) is started on
  `$PORT` and polled at `/healthz`.
- The database is a Postgres URL, or (for the service's fake server) a
  directory with one file per note.
- `conftest.py` is the real named-state hook. It gives each pytest process
  its own database copy and app address (`TEST_DATABASE_URL`,
  `TEST_BASE_URL`).
- `tests/test_ui_page.py` opens the page at 1280 px and 390 px wide. At each
  width it checks that the page lists exactly the seeded notes and runs five
  design checks: `horizontal-overflow`, `overlapping-control`,
  `accessibility` (axe-core, vendored in `tests/vendor`), `console-errors`
  and `screenshot` (against `tests/baselines/page-<width>.png`, with text made
  transparent). Then it adds a note through the form and checks that only its
  own note appears (`form-isolation`). To run several processes at the same
  time, set `UI_FIXTURE_ENTRY`, `UI_FIXTURE_PEERS` and
  `UI_FIXTURE_BARRIER_DIR`. Each process then waits until every peer has
  added its note before it checks.
- `run_tests.py` runs the suite. `.litefactory/bug-checks.yaml` runs it too.
- `UI_FIXTURE_UPDATE_BASELINES=1` rewrites the screenshot baselines from the
  current page.

The app stops by itself when the process that started it goes away, and
after at most 15 minutes.

## Broken pages

`../ui-fixture-broken/<variant>/app/page.html` replaces `app/page.html`. Each
replacement breaks exactly one design check, and every other check still
passes:

| Variant | What is wrong | Failing check |
| --- | --- | --- |
| `overflow` | a hidden 600 px wide strip, wider than a phone (fails at 390 px only) | `horizontal-overflow` |
| `overlap` | an invisible panel lies over the Add note button | `overlapping-control` |
| `missing-label` | the input has no label | `accessibility` (axe rule `label`) |
| `console-error` | an inline script calls `console.error` | `console-errors` |
| `layout-change` | a much taller green header | `screenshot` |

## Running it by hand

```sh
mkdir "$TMPDIR/db1" && TEST_DATABASE_URL="$TMPDIR/db1" python3 seeds/seed.py
TEST_DATABASE_URL="$TMPDIR/db1" PORT=8765 python3 -m uvicorn --app-dir . app.main:app --host 127.0.0.1 --port 8765 &
TEST_BASE_URL=http://127.0.0.1:8765 LF_TESTENV_CLI=lf-none-such python3 run_tests.py
```

`LF_TESTENV_CLI=lf-none-such` leaves the named-state hook inactive, so the
test uses the variables you set. If Chromium crashes on launch, the test
retries with `--no-sandbox --disable-gpu --single-process --no-zygote`.
