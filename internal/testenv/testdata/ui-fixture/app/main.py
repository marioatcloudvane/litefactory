"""The UI fixture app: lists the notes of its database copy and adds new ones.

TEST_DATABASE_URL names the copy: a postgres:// URL or, for the test
environment's directory-backed fake server, a directory holding one file per
note. The app stops itself when its parent process goes away and after at
most fifteen minutes, so a crashed test run never leaves it behind.
"""

import hashlib
import html
import os
import pathlib
import threading
import time
from urllib.parse import parse_qs

from fastapi import FastAPI, Request
from fastapi.responses import HTMLResponse, PlainTextResponse, RedirectResponse

MAX_LIFETIME_SECONDS = 15 * 60
PAGE = pathlib.Path(__file__).with_name("page.html")


def _database_url():
    url = os.environ.get("TEST_DATABASE_URL", "")
    if not url:
        raise RuntimeError("TEST_DATABASE_URL is not set")
    return url


def _is_postgres(url):
    return url.startswith(("postgres://", "postgresql://"))


def list_notes():
    url = _database_url()
    if _is_postgres(url):
        import psycopg2

        conn = psycopg2.connect(url)
        try:
            with conn, conn.cursor() as cur:
                cur.execute("SELECT body FROM notes")
                return sorted(row[0] for row in cur.fetchall())
        finally:
            conn.close()
    root = pathlib.Path(url)
    return sorted(p.read_text(encoding="utf-8") for p in root.glob("note_*") if p.is_file())


def add_note(body):
    url = _database_url()
    if _is_postgres(url):
        import psycopg2

        conn = psycopg2.connect(url)
        try:
            with conn, conn.cursor() as cur:
                cur.execute("INSERT INTO notes (body) VALUES (%s)", (body,))
        finally:
            conn.close()
        return
    name = "note_" + hashlib.sha256(body.encode("utf-8")).hexdigest()
    root = pathlib.Path(url)
    tmp = root / (".tmp_" + name)
    tmp.write_text(body, encoding="utf-8")
    os.replace(tmp, root / name)


def _watchdog():
    parent = os.getppid()
    deadline = time.monotonic() + MAX_LIFETIME_SECONDS
    while True:
        time.sleep(0.5)
        ppid = os.getppid()
        # A changed or init (1) parent means whoever started the app is gone.
        if ppid != parent or ppid == 1 or time.monotonic() > deadline:
            os._exit(0)


threading.Thread(target=_watchdog, name="ui-fixture-watchdog", daemon=True).start()

app = FastAPI()


@app.get("/healthz")
def healthz():
    return PlainTextResponse("ok")


@app.get("/")
def index():
    items = "\n".join(f"<li>{html.escape(body)}</li>" for body in list_notes())
    page = PAGE.read_text(encoding="utf-8").replace("{{records}}", items)
    return HTMLResponse(page, headers={"Cache-Control": "no-store"})


@app.post("/notes")
async def create_note(request: Request):
    raw = (await request.body()).decode("utf-8", errors="replace")
    body = parse_qs(raw, keep_blank_values=True).get("body", [""])[0].strip()
    if body:
        add_note(body)
    return RedirectResponse("/", status_code=303)
