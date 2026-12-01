-- A task whose retirement resources were all confirmed absent records the
-- inventory fingerprint it was retired with. Retirement sweeps skip it until
-- its branch, worktree or runs change, or an uncertain removal is pending.
ALTER TABLE sessions ADD COLUMN retired_fingerprint TEXT NOT NULL DEFAULT '';
