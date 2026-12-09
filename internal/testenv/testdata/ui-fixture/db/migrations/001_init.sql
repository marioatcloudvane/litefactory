-- The UI fixture's schema. The seed script creates it (Postgres) or stands in
-- for it with one file per note (directory-backed test databases).
CREATE TABLE notes (body text NOT NULL);
