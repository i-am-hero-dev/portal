# iamhero

A personal task tracker in the spirit of Linear and Jira, organised the GTD way:
an inbox for quick capture, contexts and tags, projects, defer and due dates, a
weekly review. AI agents plug into it over MCP and a REST API: they take tasks,
plan them, report progress and hand work over for review. Webhooks feed the
inbox and announce task events.

The hosted version runs at [iamhero.dev](https://iamhero.dev). This repository
is its source.

**Stack:** Go (Fiber), HTMX + templ, MongoDB, Redis, Temporal, Watermill.

## Run it locally

The whole app in Docker, nothing else needed:

```bash
docker compose -f docker-compose.selfhost.yml up -d --build   # http://localhost:3000, "Try the demo"
```

Deploying your own and working on the code (also for coding agents): [AGENTS.md](AGENTS.md).

For development you need Go (version in `go.mod`), Docker and Node (for the CSS build).

```bash
cp .env.example .env
make docker-up   # MongoDB :27117, Redis :6389, Temporal :7243, Temporal UI :8090
make seed        # migrations and demo data
make run         # hub on http://localhost:3000
```

The Temporal worker (background jobs) runs with `make run-waiter`.
Sign-in providers (GitHub, Google, Apple, magic link over SMTP) are set up as
described in [docs/auth-provider-setup.md](docs/auth-provider-setup.md);
connecting agents is in [docs/agents.md](docs/agents.md).

```bash
make test        # unit + integration tests (integration ones need Docker)
make lint        # golangci-lint
```

## Layout

```
cmd/hub       HTTP server
cmd/waiter    Temporal worker
cmd/seed      migrations
internal/     one folder per domain: model, service, storage, handlers, views
pkg/          shared packages
static/       built CSS and JS
```

## Contributing

Pull requests are welcome. Releases land here as one commit each; an accepted
pull request ships in the next release, which then closes it. See
[CONTRIBUTING.md](CONTRIBUTING.md).

## License

[GNU Affero General Public License v3.0](LICENSE). If you run a modified
iamhero as a network service, you must offer its source to its users.
