-- Registry: projects and global secrets. The first project shares this file;
-- additional projects live in projects/<id>.db.
CREATE TABLE IF NOT EXISTS projects (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL DEFAULT '',
  domain      TEXT NOT NULL DEFAULT '',
  active      INTEGER NOT NULL DEFAULT 0,
  db_path     TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS secrets (
  name        TEXT PRIMARY KEY,
  ciphertext  BLOB NOT NULL,
  updated_at  TEXT NOT NULL
);
