"""Playwright helpers and the five design checks of the UI fixture.

Every check has a fixed name that its failure message starts with:
horizontal-overflow, overlapping-control, accessibility, console-errors and
screenshot. run_design_checks runs all five at one viewport and fails once,
naming every check that failed.
"""

import base64
import json
import os
import pathlib

import pytest
from playwright.sync_api import sync_playwright

DESKTOP = {"width": 1280, "height": 800}
MOBILE = {"width": 390, "height": 844}
VIEWPORTS = [DESKTOP, MOBILE]

HERE = pathlib.Path(__file__).resolve().parent
AXE_SCRIPT = HERE / "vendor" / "axe.min.js"
BASELINES = HERE / "baselines"

# The sandboxed Chromium on some hosts crashes on a plain launch; these
# arguments make it start there.
FALLBACK_ARGS = ["--no-sandbox", "--disable-gpu", "--single-process", "--no-zygote"]

# Text is drawn transparent and scrollbars hidden before a screenshot, so a
# baseline holds across font stacks and scrollbar styles: the comparison sees
# the layout, the boxes and the colours, not the glyphs.
SCREENSHOT_CSS = (
    "* { color: transparent !important; caret-color: transparent !important; "
    "text-shadow: none !important; } "
    "html { scrollbar-width: none !important; } "
    "::-webkit-scrollbar { display: none !important; }"
)
PIXEL_TOLERANCE = 24  # per colour channel, 0..255
MAX_DIFF_RATIO = 0.01  # share of pixels allowed to differ

INTERACTIVE = "a[href], button, input, select, textarea, [role=button], [role=link], [tabindex]"


def launch_browser(playwright):
    try:
        return playwright.chromium.launch(timeout=30000)
    except Exception:  # noqa: BLE001 - any launch failure tries the fallback
        return playwright.chromium.launch(args=FALLBACK_ARGS, timeout=30000)


@pytest.fixture
def viewports():
    """The desktop and mobile viewports every page is checked at."""
    return DESKTOP, MOBILE


@pytest.fixture(scope="session")
def browser():
    with sync_playwright() as playwright:
        b = launch_browser(playwright)
        try:
            yield b
        finally:
            b.close()


@pytest.fixture(scope="session")
def browser_context(browser):
    """The one browser context of the session.

    The fallback launch runs Chromium as a single process, which serves only
    one context, so every page of the session opens in this one.
    """
    ctx = browser.new_context(viewport=DESKTOP, device_scale_factor=1)
    yield ctx
    ctx.close()


class UIPage:
    """One page at one viewport, with every console error it logged."""

    def __init__(self, context, viewport):
        self.viewport = viewport
        self.page = context.new_page()
        self.page.set_viewport_size(viewport)
        self.errors = []
        self.page.on("console", self._on_console)
        self.page.on("pageerror", lambda exc: self.errors.append(f"pageerror: {exc}"))

    def _on_console(self, msg):
        if msg.type == "error":
            self.errors.append(f"console.error: {msg.text}")

    def goto(self, url):
        self.page.goto(url, wait_until="load")

    def records(self):
        return [t.strip() for t in self.page.locator("#records li").all_inner_texts()]

    def close(self):
        self.page.close()


@pytest.fixture
def open_page(browser_context):
    pages = []

    def _open(url, viewport):
        p = UIPage(browser_context, viewport)
        pages.append(p)
        p.goto(url)
        return p

    yield _open
    for p in pages:
        p.close()


def check_horizontal_overflow(ui):
    sizes = ui.page.evaluate(
        "() => ({scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth})"
    )
    if sizes["scroll"] > sizes["client"]:
        return f"document scrollWidth {sizes['scroll']}px exceeds clientWidth {sizes['client']}px"
    return None


def check_overlapping_control(ui):
    result = ui.page.evaluate(
        """(selector) => {
          const primary = document.getElementById('primary');
          if (!primary) return 'no primary button #primary on the page';
          const visible = (el) => {
            const s = getComputedStyle(el);
            const r = el.getBoundingClientRect();
            return s.visibility !== 'hidden' && s.display !== 'none' && r.width > 0 && r.height > 0;
          };
          const describe = (el) => el.tagName.toLowerCase() + (el.id ? '#' + el.id : '') +
            (el.getAttribute('name') ? '[name=' + el.getAttribute('name') + ']' : '');
          const a = primary.getBoundingClientRect();
          const problems = [];
          for (const el of document.querySelectorAll(selector)) {
            if (el === primary || primary.contains(el) || el.contains(primary) || !visible(el)) continue;
            const b = el.getBoundingClientRect();
            const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
            const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
            if (w > 0 && h > 0) problems.push('#primary intersects ' + describe(el));
          }
          primary.scrollIntoView({block: 'center'});
          const r = primary.getBoundingClientRect();
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          if (!hit || !(hit === primary || primary.contains(hit))) {
            problems.push('the centre of #primary is covered by ' + (hit ? describe(hit) : 'nothing'));
          }
          window.scrollTo(0, 0);
          return problems.join(', ');
        }""",
        INTERACTIVE,
    )
    return result or None


def check_accessibility(ui):
    if not ui.page.evaluate("() => typeof window.axe !== 'undefined'"):
        ui.page.add_script_tag(content=AXE_SCRIPT.read_text(encoding="utf-8"))
    violations = ui.page.evaluate(
        """async () => {
          const r = await axe.run(document, {resultTypes: ['violations']});
          return r.violations.map(v => ({id: v.id, impact: v.impact}));
        }"""
    )
    bad = sorted({v["id"] for v in violations if v["impact"] in ("serious", "critical")})
    if bad:
        return "serious or critical axe violations: " + ", ".join(bad)
    return None


def check_console_errors(ui):
    if ui.errors:
        return "; ".join(ui.errors)
    return None


_COMPARE_JS = """async ([actual, expected, tolerance]) => {
  const load = (src) => new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error('cannot decode image'));
    img.src = src;
  });
  const pixels = (img) => {
    const c = document.createElement('canvas');
    c.width = img.naturalWidth;
    c.height = img.naturalHeight;
    const ctx = c.getContext('2d');
    ctx.drawImage(img, 0, 0);
    return ctx.getImageData(0, 0, c.width, c.height).data;
  };
  const a = await load(actual);
  const b = await load(expected);
  if (a.naturalWidth !== b.naturalWidth || a.naturalHeight !== b.naturalHeight) {
    return {sizeMismatch: true, actual: [a.naturalWidth, a.naturalHeight], expected: [b.naturalWidth, b.naturalHeight]};
  }
  const pa = pixels(a), pb = pixels(b);
  let differing = 0;
  for (let i = 0; i < pa.length; i += 4) {
    if (Math.abs(pa[i] - pb[i]) > tolerance || Math.abs(pa[i + 1] - pb[i + 1]) > tolerance ||
        Math.abs(pa[i + 2] - pb[i + 2]) > tolerance || Math.abs(pa[i + 3] - pb[i + 3]) > tolerance) {
      differing++;
    }
  }
  return {sizeMismatch: false, differing, total: pa.length / 4};
}"""


def _data_url(png):
    return "data:image/png;base64," + base64.b64encode(png).decode("ascii")


def compare_png(context, actual, expected):
    """Decode both PNGs in a blank page and count differing pixels."""
    page = context.new_page()
    try:
        return page.evaluate(_COMPARE_JS, [_data_url(actual), _data_url(expected), PIXEL_TOLERANCE])
    finally:
        page.close()


def check_screenshot(ui, context):
    width = ui.viewport["width"]
    baseline = BASELINES / f"page-{width}.png"
    ui.page.evaluate("() => window.scrollTo(0, 0)")
    ui.page.add_style_tag(content=SCREENSHOT_CSS)
    shot = ui.page.screenshot(full_page=False, animations="disabled", caret="hide")
    if os.environ.get("UI_FIXTURE_UPDATE_BASELINES") == "1":
        baseline.parent.mkdir(parents=True, exist_ok=True)
        baseline.write_bytes(shot)
        return None
    if not baseline.is_file():
        return f"no baseline {baseline.name}; run with UI_FIXTURE_UPDATE_BASELINES=1 against the intact page"
    result = compare_png(context, shot, baseline.read_bytes())
    if result["sizeMismatch"]:
        return f"size {result['actual']} differs from baseline {baseline.name} size {result['expected']}"
    ratio = result["differing"] / max(result["total"], 1)
    if ratio > MAX_DIFF_RATIO:
        return (
            f"{result['differing']} of {result['total']} pixels ({ratio:.1%}) differ from baseline "
            f"{baseline.name}, more than {MAX_DIFF_RATIO:.0%}"
        )
    return None


@pytest.fixture
def run_design_checks(browser_context):
    """Run all five design checks on a page.

    Returns None when all pass, otherwise one message naming every failed
    check: "design checks failed at 390px: horizontal-overflow: ...; ...".
    """

    def _run(ui):
        checks = [
            ("horizontal-overflow", lambda: check_horizontal_overflow(ui)),
            ("overlapping-control", lambda: check_overlapping_control(ui)),
            ("accessibility", lambda: check_accessibility(ui)),
            ("console-errors", lambda: check_console_errors(ui)),
            ("screenshot", lambda: check_screenshot(ui, browser_context)),
        ]
        failures = []
        for name, check in checks:
            try:
                detail = check()
            except Exception as exc:  # noqa: BLE001 - a crashed check is a failed check
                detail = f"check raised {type(exc).__name__}: {exc}"
            if detail:
                failures.append(f"{name}: {detail}")
        if failures:
            return f"design checks failed at {ui.viewport['width']}px: " + "; ".join(failures)
        return None

    return _run


def pytest_report_header(config):
    return "ui-fixture design checks: " + json.dumps([v["width"] for v in VIEWPORTS])
