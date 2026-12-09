"""Seed the UI fixture's database at TEST_DATABASE_URL with three notes.

A postgres:// or postgresql:// URL is a real database: the notes table is
created and filled. Anything else is a directory-backed test database (the
test environment's fake server): every note becomes one file in it.
"""

import hashlib
import os
import pathlib
import sys

RECORDS = ["Alpha", "Bravo", "Charlie"]


def note_file_name(body):
    return "note_" + hashlib.sha256(body.encode("utf-8")).hexdigest()


def main():
    url = os.environ.get("TEST_DATABASE_URL", "")
    if not url:
        sys.exit("seed: TEST_DATABASE_URL is not set")
    if url.startswith(("postgres://", "postgresql://")):
        import psycopg2

        conn = psycopg2.connect(url)
        try:
            with conn, conn.cursor() as cur:
                cur.execute("CREATE TABLE IF NOT EXISTS notes (body text NOT NULL)")
                cur.executemany("INSERT INTO notes (body) VALUES (%s)", [(r,) for r in RECORDS])
        finally:
            conn.close()
        return
    root = pathlib.Path(url)
    root.mkdir(parents=True, exist_ok=True)
    for body in RECORDS:
        (root / note_file_name(body)).write_text(body, encoding="utf-8")


if __name__ == "__main__":
    main()
