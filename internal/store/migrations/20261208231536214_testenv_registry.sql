-- Postgres template databases and their copies built by the test-environment
-- service (internal/testenv). Rows mirror databases on the test server, so gc
-- can tell current templates and leased copies from leaked ones.
CREATE TABLE testenv_templates (
 name TEXT PRIMARY KEY,
 repo TEXT NOT NULL,
 state TEXT NOT NULL,
 hash TEXT NOT NULL,
 status TEXT NOT NULL,
 created_at TEXT NOT NULL
);
CREATE INDEX testenv_templates_repo ON testenv_templates(repo);
CREATE TABLE testenv_copies (
 id TEXT PRIMARY KEY,
 repo TEXT NOT NULL,
 state TEXT NOT NULL,
 template TEXT NOT NULL,
 status TEXT NOT NULL,
 per_test INTEGER NOT NULL DEFAULT 0 CHECK(per_test IN (0,1)),
 created_at TEXT NOT NULL,
 leased_at TEXT
);
CREATE INDEX testenv_copies_repo ON testenv_copies(repo);
