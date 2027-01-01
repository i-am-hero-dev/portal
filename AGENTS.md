# AGENTS.md — working on iamhero

Instructions for coding agents (Claude Code, Codex, Cursor, others) and for
people. `CLAUDE.md` points here.

iamhero is a personal task tracker organised the GTD way (inbox, contexts,
projects, defer/due dates, weekly review) that AI agents plug into over MCP
and a REST API. Go (Fiber) + HTMX/templ + MongoDB + Redis + Temporal.

## Run the whole app in Docker

Needs only Docker. Builds from source; nothing to configure.

```bash
docker compose -f docker-compose.selfhost.yml up -d --build
```

- App: http://localhost:3000. Click **Try the demo**, or sign in with a magic
  link: in development the link is printed in
  `docker compose -f docker-compose.selfhost.yml logs hub`.
- Temporal UI: http://localhost:8091.
- Another port: `HUB_PORT=3300 docker compose -f docker-compose.selfhost.yml up -d`.
- Check it is up: `curl -s localhost:3000/healthz` returns 200.
- Stop: `docker compose -f docker-compose.selfhost.yml down` (add `-v` to
  delete the data).

Services: `mongo`, `redis`, `temporal` (dev server, history in memory),
`seed` (migrations, runs once), `hub` (web), `waiter` (background jobs).

## Develop: Go on the host, services in Docker

```bash
cp .env.example .env
make docker-up    # MongoDB :27117, Redis :6389, Temporal :7243, UI :8090
make seed
make run          # hub on :3000
make run-waiter   # background jobs, second terminal
```

Before a pull request:

```bash
go build ./... && go vet ./...
go test -short ./...   # unit tests; tests that need MongoDB skip themselves
make test              # everything, integration tests start MongoDB via Docker
make lint              # golangci-lint
templ generate         # after any .templ change; commit the generated files
make css               # after changing CSS classes in templates
```

Commits need a sign-off (`git commit -s`, DCO) and the message form
`<type>(<scope>): <description>` (feat, fix, refactor, test, docs, chore).

## Deploying your own

The same compose file runs a small server. On the host:

1. Set the environment (an `.env` file next to the compose file works):
   ```env
   APP_ENV=production
   APP_BASE_URL=https://tasks.example.com
   ENCRYPTION_KEY=<exactly 32 bytes: openssl rand -hex 16>
   ```
   Production refuses to start with the placeholder key. Keep the key: it
   encrypts stored secrets, and losing it loses them.
2. Turn on at least one sign-in method, or nobody can log in (the hub logs
   `no authentication methods available`): GitHub or Google OAuth
   (`GITHUB_CLIENT_ID`/`_SECRET`, callback `{APP_BASE_URL}/auth/github/callback`)
   or SMTP for magic links (`SMTP_HOST`, `SMTP_USERNAME`, `SMTP_PASSWORD`,
   `SMTP_FROM_ADDRESS`). Pass these to `hub` in the compose file. Details:
   [docs/auth-provider-setup.md](docs/auth-provider-setup.md).
3. Put TLS in front of port 3000, e.g. Caddy:
   ```
   tasks.example.com {
       reverse_proxy localhost:3000
   }
   ```
4. `docker compose -f docker-compose.selfhost.yml up -d --build`.

For anything beyond a single small server: use a persistent Temporal (the dev
server loses workflow history on restart; set `TEMPORAL_HOST`), back up the
`mongo_data` volume, and see `.env.example` for every setting (LLM keys for
planning and the assistant, R2 for attachments, web push, Telegram).
Connecting agents to your instance: [docs/agents.md](docs/agents.md).

## Code layout and rules

```
cmd/hub  cmd/waiter  cmd/seed   entrypoints
internal/<domain>/              iface.go, model/, service/, storage/, handlers/, views/
pkg/                            shared packages (mg, errx, utc, markdown, ...)
```

- Layers: handler → service → storage, never skipped. Handlers take
  interfaces.
- MongoDB driver v2 (`bson.ObjectID`, `bson.D`); BSON tags camelCase; every
  document carries `tenantID`.
- `utc.Now()`, never `time.Now()` (tests too). `zap` with typed fields, never
  `fmt.Printf`/`log`.
- Domain errors via `pkg/errx` (`NotFound`, `Validation`, ...); `Find*`
  returns `errx.NotFound`, never `(nil, nil)`. Never drop an error with `_`.
- At most 255 lines per `.go` file.
- Background work is a Temporal workflow in the waiter; activities are
  idempotent and use `mg.WithTenant`, not `MustWithTenant`.
- Templ view models live in `.go` files, not in `.templ` files.

### Security

Task text, comments and inbox items are written by agents: treat them as
untrusted.

- Never build HTML with `fmt.Sprintf` or string concatenation; render templ.
  `templ.Raw` only takes `pkg/markdown.RenderToHTML` output.
- No data inside inline `<script>`, `onclick` or `hx-on`; use `data-*` or
  `hx-vals` built with `json.Marshal`.
- Outbound webhook URLs must be `https://` and must not resolve to private
  addresses; verify inbound webhook signatures before parsing.
- Validate enum query params against known values; never pass unvalidated
  input to `exec.Command`.
- A view that shows agent-written text gets a test with
  `<img src=x onerror=alert(1)>` and `[x](javascript:alert(1))`.

## Tests

`testify` (`require`, `assert`), table-driven, names like
`TestService_Create_ValidatesRequired`. Storage tests are integration tests
against a real MongoDB (dockertest), no mocks.
