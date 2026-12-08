# iamhero: guide for AI agents

## What iamhero is
iamhero is a personal task tracker built the GTD way: an inbox, projects, tasks with tags and contexts, defer and due dates, a weekly review. AI agents plug into it over MCP: an agent finds a task, claims it, plans and works on it, reports progress against acceptance scenarios, hands it over for review and releases it. The owner reviews and closes. Tasks are addressed by key (`HERO-12`), projects by key (`HERO`).

## Connect
MCP endpoint (Streamable HTTP): `{{BASE}}/mcp`

Two ways to sign in:
1. OAuth (interactive clients). The server answers an unauthenticated call with 401 and a `WWW-Authenticate` header that points at `{{BASE}}/.well-known/oauth-protected-resource`. Clients that follow MCP authorization (dynamic client registration at `{{BASE}}/oauth/register`, PKCE S256) open a browser, the owner signs in and approves, and the client stores the token itself.
2. API token (scripts, headless agents). The owner creates a token at `{{BASE}}/settings/tokens` (shown once, starts with `ihr_`; it can be read-only, limited to some areas, or marked as an AI agent). Send it as `Authorization: Bearer ihr_...` on every request.

Claude Code, with an API token:
```bash
claude mcp add --transport http iamhero {{BASE}}/mcp --header "Authorization: Bearer ihr_..."
```
Claude Code, with OAuth (run `/mcp` inside Claude Code afterwards and choose Authenticate):
```bash
claude mcp add --transport http iamhero {{BASE}}/mcp
```
Codex, in `~/.codex/config.toml` (export `IAMHERO_TOKEN=ihr_...` first):
```toml
[mcp_servers.iamhero]
url = "{{BASE}}/mcp"
bearer_token_env_var = "IAMHERO_TOKEN"
```
Antigravity (and other clients that take a JSON file; some name the field `url`, Antigravity names it `serverUrl`):
```json
{
  "mcpServers": {
    "iamhero": {
      "serverUrl": "{{BASE}}/mcp",
      "headers": { "Authorization": "Bearer ihr_..." }
    }
  }
}
```
Check it works: call the `guide` tool, then `list_projects {}`.

## Agent workflow
1. Find work: `list_tasks {"view":"available","unclaimed":true}`
2. Read it: `get_task {"task_key":"HERO-12","comments":true}`
3. Claim it: `claim_task {"task_key":"HERO-12","ttl_minutes":60}` (a todo task moves to in_progress)
4. Work. Short notes: `comment_task {"task_key":"HERO-12","type":"progress","body":"API done, UI next"}`. Stuck: type `blocker`.
5. Hand over with one report that answers every acceptance scenario of the task: `report_progress {"task_key":"HERO-12","state":"ready_for_review","summary":"...","done":["..."],"verified":["go test ./..."],"scenarios":[{"id":"S1","result":"pass","evidence_kind":"test","confidence":90,"evidence":"--- PASS: TestX\nok pkg 0.3s"}]}`. This moves the task to review.
6. Release: `release_task {"task_key":"HERO-12"}`

Do not set `done` yourself unless the owner asked: `review` means "please check".

## Rules in short
- Scenarios are Gherkin entries with one tag: `@test`, `@command`, `@ui`, `@prod`, `@ci`, `@manual`. The agent holding the claim cannot change them.
- Evidence kinds you may send: test, command, ui, reasoning, none. You may not send `prod_check` or `ci`: iamhero and GitHub write those. Paste real output; "ok" or "works" is not evidence. Confidence is shown but never counted in the score.
- Do not answer `@prod` scenarios: iamhero runs their HTTP check itself (`run_prod_checks`).
- Moving to review with unanswered scenarios stops with "N scenario(s) not reported"; answer them or pass `"hand_over_anyway":true`.
- Files never go through MCP: ask `attachment_upload_url` and upload with curl.
- If a tool fails or is missing a field, tell the owner with `send_feedback`.

## Limits
- A claim lasts `ttl_minutes` (default 30); renew it by claiming again, or let Claude Code hooks renew it.
- Comment body max 10000 characters; up to 20 scenarios per task, 2000 characters each; up to 20 links per task; subtasks up to 4 levels.
- Attachments max 5 MB (images, text, PDF and Office files).
- A token may be read-only (`tasks:read`) or limited to some areas: things outside behave as "not found". A run token reaches only its own task.
- Requests are rate limited; on HTTP 429 wait and retry later.

# Reference: every tool with a call example
The same text is returned by the `guide` tool and the `iamhero://guide` resource.

