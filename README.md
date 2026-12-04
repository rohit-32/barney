# Barney 2

Self-hosted cold-outreach engine. One Go binary:

- **Echo v5** for `/api/v1` (the server is API-only)
- **eino** `compose.Graph` for the outreach heartbeat
- **Enrich.so** for people, titles and email verification
- **SMTP + IMAP** for sending and replies
- **SQLite** (`modernc.org/sqlite`, CGO off) for state
- The dashboard is static `docs/index.html`, opened directly from disk. The
  Go server never serves HTML. No Node, no React, no build step.

The full build contract lives in `PROMPT.md` (local, untracked). Build progress is in
`docs/tracker.html`; the zoomable diagram is in `docs/flow.html`.

## Commits

```bash
make commit MSG="feat(store): add schema and idempotent migrate"
make checkpoint MSG="feat(agent): wire discovery node"   # runs tests first
```

## Run

```bash
cp .env.example .env
openssl rand -base64 32          # paste into BARNEY_MASTER_KEY
make build && make run           # API on http://127.0.0.1:8080
open docs/index.html              # static dashboard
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

Scaffold. The engine phases are tracked in `docs/tracker.html` and specified in
`PROMPT.md`.
