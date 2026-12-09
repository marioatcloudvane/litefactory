-- Flaky-test quarantine and nightly multi-seed runs of an Implement feature.
-- A quarantine is accepted only from a triage answer of the test manager and
-- always names an issue; it expires seven days after it was created, and the
-- test counts again from then on. A nightly run tests the feature head once per
-- random-order seed; its failures carry their seed.
CREATE TABLE implement_quarantines (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 parent TEXT NOT NULL CHECK(length(parent)>0),
 generation INTEGER NOT NULL CHECK(generation>0),
 test_id TEXT NOT NULL CHECK(length(test_id)>0),
 issue TEXT NOT NULL CHECK(length(issue)>0),
 author TEXT NOT NULL CHECK(length(author)>0),
 reason TEXT NOT NULL DEFAULT '',
 triage_attempt_id INTEGER NOT NULL CHECK(triage_attempt_id>0),
 created_at TEXT NOT NULL,
 expires_at TEXT NOT NULL
);
CREATE INDEX implement_quarantines_parent ON implement_quarantines(parent,expires_at);

CREATE TABLE implement_nightly_runs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 parent TEXT NOT NULL CHECK(length(parent)>0),
 generation INTEGER NOT NULL CHECK(generation>0),
 commit_sha TEXT NOT NULL CHECK(length(commit_sha) IN (40,64)),
 seeds TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('clean','failed')),
 reason TEXT NOT NULL DEFAULT '',
 failures TEXT NOT NULL DEFAULT '[]',
 started_at TEXT NOT NULL,
 finished_at TEXT NOT NULL
);
CREATE INDEX implement_nightly_runs_parent ON implement_nightly_runs(parent,generation,id);
