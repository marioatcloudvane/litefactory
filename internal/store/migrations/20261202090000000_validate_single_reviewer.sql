-- litefactory:rebuild-tables validate_reviews
-- Validate runs one reviewer (role 'reviewer') instead of three. Rows of the
-- three retired reviewer roles stay readable as history.
CREATE TABLE validate_reviews_rebuild (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 instance_id INTEGER NOT NULL CHECK(instance_id>0),
 role TEXT NOT NULL CHECK(role IN ('reviewer','acceptance','code','architecture')),
 commit_sha TEXT NOT NULL CHECK(length(commit_sha) IN (40,64)),
 tree_digest TEXT NOT NULL DEFAULT '',
 suite_run_id INTEGER NOT NULL DEFAULT 0,
 attempt TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('pending','accepted','failed','malformed')),
 reason TEXT NOT NULL DEFAULT '',
 findings TEXT NOT NULL DEFAULT '[]',
 started_at TEXT NOT NULL,
 finished_at TEXT NOT NULL DEFAULT '',
 UNIQUE(instance_id,role,commit_sha),
 CHECK(state='pending' OR length(finished_at)>0)
);
INSERT INTO validate_reviews_rebuild(id,instance_id,role,commit_sha,tree_digest,suite_run_id,attempt,state,reason,findings,started_at,finished_at)
 SELECT id,instance_id,role,commit_sha,tree_digest,suite_run_id,attempt,state,reason,findings,started_at,finished_at FROM validate_reviews;
DROP TABLE validate_reviews;
ALTER TABLE validate_reviews_rebuild RENAME TO validate_reviews;
