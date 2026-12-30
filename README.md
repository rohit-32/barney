# Barney 2

Self-hosted cold-outreach engine. One Go binary:

- **Echo v5** for `/api/v1` and the dashboard
- **eino** `compose.Graph` for the outreach heartbeat
- **Enrich.so** for people, titles and email verification
- **SMTP + IMAP** for sending and replies
- **SQLite** (`modernc.org/sqlite`, CGO off) for state; each project has its
  own workspace database, so projects never share companies or drafts
- The dashboard is a **React + TanStack Query** app in `web/`, built by Vite
  and embedded in the binary. Echo serves it at `/`; no runtime Node.
- **Admin logs** under Config → Logs: API requests, auth events, worker runs,
  job failures, assistant tool calls and the existing audit trail are stored in
  `data/logs.db` (shared by API and worker processes) with filters, live tail
  and CSV export. Retention defaults to 14 days / 200,000 rows
  (`BARNEY_LOG_RETENTION_DAYS`, `BARNEY_LOG_MAX_ROWS`). Secrets, request bodies,
  prompts and email bodies are never logged.
- **Assistant** dock on every screen: a separate chat agent that researches
  sites (headless Chrome), edits the ICP and offers, writes sequences, manages
  campaigns and opens forms. It can never send email or see a password, and it
  never exposes keys, models or raw database access.

The full build contract lives in `PROMPT.md` (local, untracked). `docs/*.html` are
design references only (mock, tracker, flow diagram); they are not served.

## Commits

```bash
make commit MSG="feat(store): add schema and idempotent migrate"
make checkpoint MSG="feat(agent): wire discovery node"   # runs tests first
```

## Run

Authentication is mandatory. Set `BARNEY_ADMIN_USERNAME`,
`BARNEY_ADMIN_PASSWORD` and `BARNEY_JWT_SECRET` (at least 32 bytes) in `.env`; the binary refuses to start
without them. The dashboard redirects to `/login`, and every `/api/v1` route
except login/refresh is protected by a 15-minute JWT with a rotating refresh
cookie.

The port defaults to **8181**; `.env` is read at boot. For a server behind a
reverse proxy, set `BIND_HOST=0.0.0.0` (and optionally `PORT`) and terminate
TLS at the proxy, forwarding `X-Forwarded-Proto: https` so the refresh cookie
is marked `Secure`. Authentication is built in (see above), so the proxy does
not need to authenticate requests itself.


```bash
cp .env.example .env
openssl rand -base64 32          # paste into BARNEY_MASTER_KEY
make build && make run           # dashboard + API on http://127.0.0.1:8181
```

Modes: `MODE=all` (default), `api`, `worker`. The registry lives in
`data/barney.db`; extra projects live in `data/projects/<id>.db`. Switch
projects from the sidebar dropdown; the heartbeat runs every project.

## Docker

The published image is `ghcr.io/rohit-32/barney:latest` (tags: `latest`,
`main`, `vX.Y.Z`, and `sha-<short>`).

Local Docker Compose:

```bash
cp .env.example .env   # set credentials and BARNEY_JWT_SECRET
docker compose up -d --build
```

Dokploy **Stack** app:

1. Make the GHCR package public (or configure a GHCR registry in Dokploy).
2. Create a Stack app from this repo with compose path `docker-stack.yml`
   (or paste the file).
3. Add environment variables: `BARNEY_ADMIN_USERNAME`,
   `BARNEY_ADMIN_PASSWORD`, `BARNEY_JWT_SECRET`; optionally
   `BARNEY_IMAGE_TAG` to pin a version.
4. In Domains, add the host for service `barney` on port `8181`, then deploy.

Dokploy runs `docker stack deploy --prune --with-registry-auth`, so private
GHCR pulls work once a registry is configured.

GitHub Actions deploys automatically after a successful image publish on
`main` or a `v*` tag. Configure repository secrets
`DOKPLOY_STACK_APPLICATION_ID` and `DEPLOY_API_KEY` (and optional
repository variable `DOKPLOY_URL`, default `https://d.outworldconcepts.com`), then
trigger a deploy-only run manually from **Actions → Publish container image →
Run workflow → deploy_only**, or with
`gh workflow run publish.yml -f deploy_only=true`. Data lives in the `barney-data`
volume. The service joins Dokploy's external `dokploy-network` so Traefik can
reach port 8181. For plain Docker Swarm without Dokploy, create that network
(`docker network create -d overlay --attachable dokploy-network`), `cp
.env.example .env`, export it, run
`docker stack deploy -c docker-stack.yml barney`, and put a TLS reverse proxy
in front or uncomment the `ports` line in the stack file. The service uses
`stop-first` so SQLite never has two writers.

## Keys

| Key | Unlocks |
|---|---|
| `SERPER_API_KEY` | discovery, chat research |
| `ENRICH_API_KEY` | people search + verification |
| `DATAFORSEO_LOGIN` / `DATAFORSEO_PASSWORD` | SERP rank signals, chat research |
| `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` / `COMMANDCODE_API_KEY` | writer, replies, **assistant** |
| Mailbox credentials (Settings) | sending and polling — per mailbox: SMTP/IMAP, Gmail API or Microsoft Graph; there are no `SMTP_*` env keys |
| `BARNEY_CHROME` / `BARNEY_CDP_URL` | which browser renders sites |

Keys may also be entered in Settings and are stored AES-GCM encrypted; saving
or deleting one takes effect immediately (discovery, enrichment, SERP ranks
and the model hot-swap — no restart), except that a key set in the environment
still wins over the stored one. No key
is required to boot; the wizard and dashboard work without one. The assistant
needs a tool-capable model key (Anthropic, OpenAI or CommandCode); without one
the dock explains what to add.

Set `BARNEY_MOCK_MODEL=1` to give the assistant a scripted model and exercise
the tool loop without a provider.

## Status

v1. Build the UI with `make ui` (or `make build`), then open
`http://127.0.0.1:8181`. The engine phases live in `PROMPT.md`.

## License

Barney 2 is licensed under the **GNU Affero General Public License v3.0**.
See [LICENSE](LICENSE). If the AGPL does not fit your organization, a
commercial license is available — see [COMMERCIAL.md](COMMERCIAL.md).
