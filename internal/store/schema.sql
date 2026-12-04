-- Applied idempotently at startup. No destructive migrations in v1.
CREATE TABLE IF NOT EXISTS projects (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL DEFAULT '',
  domain      TEXT NOT NULL DEFAULT '',
  active      INTEGER NOT NULL DEFAULT 1,
  created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
  key         TEXT PRIMARY KEY,
  value       TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS secrets (
  name        TEXT PRIMARY KEY,
  ciphertext  BLOB NOT NULL,
  updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS mailboxes (
  id              TEXT PRIMARY KEY,
  provider        TEXT NOT NULL,
  email           TEXT NOT NULL,
  display_name    TEXT NOT NULL DEFAULT '',
  credential_name TEXT NOT NULL,
  daily_cap       INTEGER NOT NULL DEFAULT 50,
  warmup_day      INTEGER NOT NULL DEFAULT 1,
  warmup_started  TEXT NOT NULL DEFAULT '',
  send_window     TEXT NOT NULL DEFAULT '09:00-17:00',
  timezone        TEXT NOT NULL DEFAULT 'UTC',
  status          TEXT NOT NULL DEFAULT 'ok',
  dmarc           INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS mailboxes_email ON mailboxes(email);

CREATE TABLE IF NOT EXISTS companies (
  id          TEXT PRIMARY KEY,
  domain      TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL DEFAULT '',
  size        INTEGER NOT NULL DEFAULT 0,
  geo         TEXT NOT NULL DEFAULT '',
  score       INTEGER NOT NULL DEFAULT 0,
  status      TEXT NOT NULL DEFAULT 'new',
  reason      TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS companies_status ON companies(status, score DESC);

CREATE TABLE IF NOT EXISTS observations (
  id          TEXT PRIMARY KEY,
  company_id  TEXT NOT NULL,
  signal_code TEXT NOT NULL,
  value_text  TEXT NOT NULL DEFAULT '',
  confidence  REAL NOT NULL DEFAULT 0.5,
  evidence    TEXT NOT NULL DEFAULT '',
  observed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS observations_company ON observations(company_id, signal_code);
CREATE UNIQUE INDEX IF NOT EXISTS observations_unique ON observations(company_id, signal_code, value_text);

CREATE TABLE IF NOT EXISTS prospects (
  id            TEXT PRIMARY KEY,
  company_id    TEXT NOT NULL,
  name          TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL DEFAULT '',
  email         TEXT NOT NULL DEFAULT '',
  email_status  TEXT NOT NULL DEFAULT 'unknown',
  score         INTEGER NOT NULL DEFAULT 0,
  status        TEXT NOT NULL DEFAULT 'new',
  linkedin_url  TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  UNIQUE(company_id, email)
);
CREATE INDEX IF NOT EXISTS prospects_company ON prospects(company_id, score DESC);
CREATE INDEX IF NOT EXISTS prospects_email ON prospects(email);

CREATE TABLE IF NOT EXISTS templates (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  offer       TEXT NOT NULL DEFAULT '',
  steps       TEXT NOT NULL DEFAULT '[]',
  created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS campaigns (
  id          TEXT PRIMARY KEY,
  template_id TEXT NOT NULL,
  status      TEXT NOT NULL DEFAULT 'active',
  sequence    TEXT NOT NULL DEFAULT '[]',
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS campaigns_template ON campaigns(template_id);

CREATE TABLE IF NOT EXISTS outbox (
  id           TEXT PRIMARY KEY,
  prospect_id  TEXT NOT NULL,
  mailbox_id   TEXT NOT NULL DEFAULT '',
  campaign_id  TEXT NOT NULL DEFAULT '',
  step         INTEGER NOT NULL DEFAULT 1,
  subject      TEXT NOT NULL DEFAULT '',
  body         TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'draft',
  send_at      TEXT NOT NULL DEFAULT '',
  kind         TEXT NOT NULL DEFAULT 'cold',
  thread_id    TEXT NOT NULL DEFAULT '',
  in_reply_to  TEXT NOT NULL DEFAULT '',
  signal_code  TEXT NOT NULL DEFAULT '',
  score        INTEGER NOT NULL DEFAULT 0,
  error        TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  sent_at      TEXT NOT NULL DEFAULT '',
  UNIQUE(prospect_id, step)
);
CREATE INDEX IF NOT EXISTS outbox_status ON outbox(status, send_at);
CREATE INDEX IF NOT EXISTS outbox_prospect ON outbox(prospect_id);

CREATE TABLE IF NOT EXISTS conversations (
  id             TEXT PRIMARY KEY,
  prospect_id    TEXT NOT NULL,
  company_id     TEXT NOT NULL,
  status         TEXT NOT NULL DEFAULT 'open',
  last_intent    TEXT NOT NULL DEFAULT '',
  snoozed_until  TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS conversations_prospect ON conversations(prospect_id);

CREATE TABLE IF NOT EXISTS inbound_messages (
  id                  TEXT PRIMARY KEY,
  prospect_id         TEXT NOT NULL DEFAULT '',
  company_id          TEXT NOT NULL DEFAULT '',
  from_addr           TEXT NOT NULL,
  subject             TEXT NOT NULL DEFAULT '',
  body                TEXT NOT NULL DEFAULT '',
  kind                TEXT NOT NULL DEFAULT 'reply',
  internet_message_id TEXT NOT NULL UNIQUE,
  received_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS inbound_company ON inbound_messages(company_id, received_at DESC);

CREATE TABLE IF NOT EXISTS suppressions (
  id          TEXT PRIMARY KEY,
  value       TEXT NOT NULL,
  kind        TEXT NOT NULL DEFAULT 'email',
  reason      TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL DEFAULT 'manual',
  created_at  TEXT NOT NULL,
  UNIQUE(value, kind)
);

CREATE TABLE IF NOT EXISTS jobs (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL,
  subject_id  TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL DEFAULT 'pending',
  run_at      TEXT NOT NULL,
  attempts    INTEGER NOT NULL DEFAULT 0,
  lease_until TEXT NOT NULL DEFAULT '',
  last_error  TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_active ON jobs(kind, subject_id) WHERE status IN ('pending','running');
CREATE INDEX IF NOT EXISTS jobs_due ON jobs(status, run_at);

CREATE TABLE IF NOT EXISTS events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  kind       TEXT NOT NULL,
  text       TEXT NOT NULL,
  needs_you  INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS events_recent ON events(id DESC);

CREATE TABLE IF NOT EXISTS usage_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  provider   TEXT NOT NULL,
  model      TEXT NOT NULL DEFAULT '',
  credits    REAL NOT NULL DEFAULT 0,
  tokens     INTEGER NOT NULL DEFAULT 0,
  cost       REAL NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS usage_provider ON usage_events(provider, created_at DESC);

-- Assistant conversations. One thread per project; tool calls are persisted so
-- the dock survives a reload and a restart.
CREATE TABLE IF NOT EXISTS chat_messages (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL,
  role        TEXT NOT NULL,
  content     TEXT NOT NULL DEFAULT '',
  tool_calls  TEXT NOT NULL DEFAULT '[]',
  tool_name   TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_messages_thread ON chat_messages(project_id, created_at);

-- Reversible writes made by the assistant, so any change can be undone.
CREATE TABLE IF NOT EXISTS chat_undo (
  id          TEXT PRIMARY KEY,
  message_id  TEXT NOT NULL,
  target      TEXT NOT NULL,
  key         TEXT NOT NULL DEFAULT '',
  before_json TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
