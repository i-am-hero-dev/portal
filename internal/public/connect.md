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
Name the computer (optional, recommended when several computers use the same kind of token): add `--header "X-Machine: $(hostname -s)"` to either command (letters, digits, `.`, `-`, `_`, at most 40). Everything the token does then shows in the task activity as `<token name> · key <id> @ <machine>`; the key id is the one listed at `{{BASE}}/settings/tokens`. Without the header the line shows the token name and key only.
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

## Messages from the owner into a running session
The owner can write to an open agent session from the Sessions page; the answer comes back under the message. One background program per computer carries them: `iamhero serve` (installed as a login service by `iamhero install`, signed in once with `iamhero login`). No extra MCP server is needed.
- Claude Code (2.1+, any session on the machine): nothing to set up. A message arrives as a cross-session message; answer with SendMessage to the address it names, or with the `reply_to_owner` tool. A session started with `--dangerously-skip-permissions` holds these messages for a manual "Deliver" unless Claude Code's setting `crossSessionInbound` is `"accept"` (/config → Messaging); that is your call, iamhero does not change it.
- Codex CLI (0.178+, with its app-server daemon running): `iamhero codex on`. Every thread open in a Codex TUI shows as "Codex · …"; a message starts a turn there (or joins the running one) and the turn's final answer is the reply. Approvals stay in the TUI. `iamhero codex off` stops it.
- Pi (1.10+): `iamhero pi install`, then `/reload` in open sessions. A message arrives as a prompt; while Pi works it waits as a follow-up and runs after the current run, and a message that starts with `!steer ` goes into the running one instead. The run's final answer is the reply. `iamhero pi uninstall` stops it.
- Check: `iamhero doctor` lists the session relay, the Codex channel and the Pi extension. On the Sessions page a message shows sent, read, unsure (the write broke off; it is not resent by itself) or not delivered.
- Older setups ran a per-session channel (`iamhero channel`, MCP server `iamhero-channel`). It still works as a fallback but is no longer needed; if both run, each message still arrives once. To roll back a machine, start Claude Code with the channel again (`IAMHERO_CHANNEL=1 claude --channels plugin:iamhero@iamhero`), and run `iamhero codex off` and `iamhero pi uninstall`; the background program can keep running, nothing arrives twice.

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

