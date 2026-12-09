"""The UI fixture's one end-to-end test.

It runs against the database copy and app address the test environment
hands this process (TEST_DATABASE_URL, TEST_BASE_URL): the page lists exactly
the seeded records at desktop and mobile width, passes the design checks,
and a note entered through the form shows up in this copy only.
"""

import os
import pathlib
import secrets
import time

import pytest

SEEDED = ["Alpha", "Bravo", "Charlie"]
BARRIER_TIMEOUT_SECONDS = 60


def _base_url():
    url = os.environ.get("TEST_BASE_URL", "")
    if not url:
        pytest.fail("TEST_BASE_URL is not set: the test environment started no app for this test", pytrace=False)
    return url.rstrip("/") + "/"


def _wait_for_peers(entry):
    barrier = os.environ.get("UI_FIXTURE_BARRIER_DIR")
    if not barrier:
        return
    barrier_dir = pathlib.Path(barrier)
    (barrier_dir / f"{entry}.ready").write_text("ready", encoding="utf-8")
    peers = [p.strip() for p in os.environ.get("UI_FIXTURE_PEERS", "").split(",") if p.strip()]
    deadline = time.monotonic() + BARRIER_TIMEOUT_SECONDS
    while True:
        missing = [p for p in peers if not (barrier_dir / f"{p}.ready").exists()]
        if not missing:
            return
        if time.monotonic() > deadline:
            pytest.fail(f"form-isolation: peers never got ready: {', '.join(missing)}", pytrace=False)
        time.sleep(0.1)


@pytest.mark.state("initialized")
def test_page_lists_its_copy_and_passes_design_checks(open_page, run_design_checks, viewports):
    url = _base_url()
    failures = []
    desktop, mobile = viewports
    for viewport in (desktop, mobile):
        ui = open_page(url, viewport)
        records = ui.records()
        if records != SEEDED:
            failures.append(f"seeded-records at {viewport['width']}px: listed {records}, want {SEEDED}")
        message = run_design_checks(ui)
        if message:
            failures.append(message)
    if failures:
        pytest.fail("\n".join(failures), pytrace=False)

    entry = os.environ.get("UI_FIXTURE_ENTRY") or f"entry-{secrets.token_hex(6)}"
    ui = open_page(url, desktop)
    ui.page.fill("#body", entry)
    with ui.page.expect_navigation(wait_until="load"):
        ui.page.click("#primary")
    _wait_for_peers(entry)
    ui.page.reload(wait_until="load")
    records = ui.records()
    want = sorted(SEEDED + [entry])
    if records != want:
        pytest.fail(f"form-isolation: listed {records}, want exactly {want}", pytrace=False)
