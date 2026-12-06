# Store migrations

Every `.sql` file here is embedded into the binary and applied by
`store.Migrate`, one transaction per file, in version order. The version is
the numeric filename prefix and is recorded in `schema_migrations.version`.

## Adding a migration

1. Name the file after the current UTC time to the millisecond:
   `YYYYMMDDHHMMSSmmm_description.sql`, for example
   `20261201143005123_add_widget_index.sql` (`date -u +%Y%m%d%H%M%S000` is
   close enough; bump the last digits if you add several at once).
2. Never take "the highest number plus one", and never add a new `NNNN_` file:
   the four-digit sequence is frozen at `0105` and the loader refuses `0106`
   and above.
3. Put dependent changes in files with increasing timestamps, in dependency
   order. Timestamps order files; they do not check SQL dependencies.
4. Never rename or edit a file that has shipped: databases record it by its
   version.

## Why timestamps

Two branches built from the same base both used to take the next number, and
the store refused to open after both merged (Bug #501). Timestamped versions
from different branches do not collide, and the store applies every version it
has not recorded, so a branch that merges later with an earlier timestamp
still applies on existing databases.

Legacy `0001`-`0105` sort before every timestamp, so existing databases need
no change.

## Checks

- `go test ./internal/store -run TestEmbeddedMigrationsAreWellFormed` fails on
  a duplicate version or a misnamed file.
- The Implement merge step runs the same check on the integration branch and
  parks a story whose migration shares a version with one already merged.
- The loader refuses the same at daemon start, as a last resort.
