# Barney 2

Self-hosted cold-outreach engine. One Go binary:

- **Echo v5** for the dashboard and `/api/v1`
- **eino** `compose.Graph` for the outreach heartbeat
- **Enrich.so** for people, titles and email verification
- **SMTP + IMAP** for sending and replies
- **SQLite** (`modernc.org/sqlite`, CGO off) for state
- The dashboard is `web/index.html`, a single embedded file built from the
  interactive mock. No Node, no React, no build step.

The full build contract lives in `PROMPT.md` (local, untracked). Build progress is at
`/tracker.html`; the zoomable system and pipeline diagram is at `/flow.html`.

## Commits

```bash
make commit MSG="feat(store): add schema and idempotent migrate"
make checkpoint MSG="feat(agent): wire discovery node"   # runs tests first
```

## Run

```bash
cp .env.example .env
openssl rand -base64 32          # paste into BARNEY_MASTER_KEY
make build && make run           # http://127.0.0.1:8080
```

Modes: `MODE=all` (default), `api`, `worker`. Data lives in
`data/barney.db`.

## Keys

| Key | Unlocks |
|---|---|
| `SERPER_API_KEY` | discovery |
| `ENRICH_API_KEY` | people search + verification |
| `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` | writer + reply drafts |
| `SMTP_*` / `IMAP_*` | sending and polling |

Keys may also be entered in Settings and are stored AES-GCM encrypted. No key
is required to boot; the wizard and dashboard work without one.

## Status

Scaffold. The engine phases are tracked in `web/tracker.html` and specified in
`PROMPT.md`.
