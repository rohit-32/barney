# Barney 2

Self-hosted cold-outreach engine. One Go binary:

- **Echo v5** for `/api/v1` and the dashboard
- **eino** `compose.Graph` for the outreach heartbeat
- **Enrich.so** for people, titles and email verification
- **SMTP + IMAP** for sending and replies
- **SQLite** (`modernc.org/sqlite`, CGO off) for state
- The dashboard is a **React + TanStack Query** app in `web/`, built by Vite
  and embedded in the binary. Echo serves it at `/`; no runtime Node.

The full build contract lives in `PROMPT.md` (local, untracked). `docs/*.html` are
design references only (mock, tracker, flow diagram); they are not served.

## Commits

```bash
make commit MSG="feat(store): add schema and idempotent migrate"
make checkpoint MSG="feat(agent): wire discovery node"   # runs tests first
```

## Run

```bash
cp .env.example .env
openssl rand -base64 32          # paste into BARNEY_MASTER_KEY
make build && make run           # dashboard + API on http://127.0.0.1:8080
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

v1. Build the UI with `make ui` (or `make build`), then open
`http://127.0.0.1:8080`. The engine phases live in `PROMPT.md`.
