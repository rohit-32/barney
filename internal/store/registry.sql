-- Registry: projects and global secrets. The first project shares this file;
-- additional projects live in projects/<id>.db.
CREATE TABLE IF NOT EXISTS projects (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL DEFAULT '',
  domain      TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  active      INTEGER NOT NULL DEFAULT 0,
  db_path     TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS secrets (
  name        TEXT PRIMARY KEY,
  ciphertext  BLOB NOT NULL,
  updated_at  TEXT NOT NULL
);

-- Refresh tokens are opaque, hashed at rest, rotated on every use.
CREATE TABLE IF NOT EXISTS refresh_tokens (
  token_hash  TEXT PRIMARY KEY,
  subject     TEXT NOT NULL DEFAULT 'admin',
  expires_at  TEXT NOT NULL,
  revoked_at  TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
