-- Implement suite results: one row per full suite run on the feature
-- (integration) branch after a story merge, and one row per test of that run.
-- A run is recorded whole once it is finished; clean opens the merge gate and
-- regression closes it. The tests of the latest clean run are the green
-- baseline a later run is compared against.
CREATE TABLE implement_suite_runs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 parent TEXT NOT NULL CHECK(length(parent)>0),
 generation INTEGER NOT NULL CHECK(generation>0),
 commit_sha TEXT NOT NULL CHECK(length(commit_sha) IN (40,64)),
 story_key TEXT NOT NULL DEFAULT '',
 seed INTEGER NOT NULL,
 reran INTEGER NOT NULL DEFAULT 0 CHECK(reran IN (0,1)),
 state TEXT NOT NULL CHECK(state IN ('clean','regression')),
 reason TEXT NOT NULL DEFAULT '',
 baseline_run_id INTEGER REFERENCES implement_suite_runs(id),
 reported_at TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL,
 finished_at TEXT NOT NULL
);
CREATE INDEX implement_suite_runs_parent ON implement_suite_runs(parent,generation,id);

CREATE TABLE implement_suite_tests (
 run_id INTEGER NOT NULL REFERENCES implement_suite_runs(id),
 parent TEXT NOT NULL,
 test_id TEXT NOT NULL CHECK(length(test_id)>0),
 status TEXT NOT NULL CHECK(status IN ('passed','failed','error','skipped','missing')),
 rerun_status TEXT NOT NULL DEFAULT '' CHECK(rerun_status IN ('','passed','failed','error','skipped','missing')),
 regression INTEGER NOT NULL DEFAULT 0 CHECK(regression IN (0,1)),
 note TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(run_id,test_id)
) WITHOUT ROWID;
