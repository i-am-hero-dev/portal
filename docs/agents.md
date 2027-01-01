# Connecting AI agents

iamhero exposes the task tracker to agents in two ways. Both use a personal
API token created at **/settings/tokens** (shown once; only a hash is stored).

| Token setting | Effect |
|---|---|
| Read tasks (`tasks:read`) | list/get tasks and projects |
| Change tasks (`tasks:write`) | create/update tasks, comment, tag (implies read) |
| Who uses it: AI agent | comments and description history show the agent as author |

Tokens work only on `/api/v1/*`, `/api/projects*` and `/mcp`. Billing, token
management and the web pages need a browser session.

## MCP (Claude Code, other MCP clients)

Streamable HTTP endpoint: `POST https://iamhero.dev/mcp` (stateless).

```bash
claude mcp add --transport http iamhero https://iamhero.dev/mcp \
  --header "Authorization: Bearer ihr_…"
```

Tools: `list_projects`, `list_tasks`, `get_task`, `create_task`,
`update_task`, `comment_task`, `set_tag`, `remove_tag`. Tasks are addressed
by key (`HERO-12`), projects by key (`HERO`).

## JSON API

```bash
curl -H "Authorization: Bearer ihr_…" "https://iamhero.dev/api/v1/tasks?projectID=<id>"
curl -H "Authorization: Bearer ihr_…" -X POST https://iamhero.dev/api/v1/tasks/<id>/comments \
  -H 'Content-Type: application/json' -d '{"body":"done with step 1","type":"progress"}'
```

Comment types: `note`, `progress`, `blocker`, `review`, `decision`, `design`, `system`.

## Claiming work

Before working on a task an agent should claim it (`claim_task` / `POST
/api/v1/tasks/:id/claim {"ttlMinutes":30}`) and renew the claim while it works.
Another agent's claim attempt gets 409 until the lease expires.
`list_tasks` with `view: "available", unclaimed: true` lists what is free to pick.

## Webhooks (Settings → Webhooks, browser session only)

**Outgoing:** choose events (`task.created`, `task.updated`, `task.completed`,
`task.deleted`, `task.comment.created`, `task.claimed`, `task.released`,
`thought.created`) and an https URL. Each delivery is a POST with JSON
`{"id","type","occurred_at","data"}` and headers `X-Iamhero-Event`,
`X-Iamhero-Delivery`, `X-Iamhero-Signature: sha256=<hex HMAC-SHA256(secret, body)>`.
Failed deliveries are retried twice (1s, 4s); the last status shows on the page.
Private, loopback and link-local addresses are refused.

**Incoming:** "Create inbox URL" gives `https://iamhero.dev/hooks/in/ihk_…` and a
signing secret, both shown once. POST text, or JSON with `content` / `text` /
`message` / `title`+`body`, with header
`X-Iamhero-Signature: sha256=<hex HMAC-SHA256(secret, raw body)>`; the result
lands in the inbox (source `webhook`). Max 64 KB; 404 for unknown tokens, 401
for a missing or wrong signature. Hooks created before 2026-11-26 have no
secret and reject every post: delete and recreate them.

## Tags and contexts

Tags are GTD contexts. Nest them with `/` (`errands/hardware`, up to four
levels); filtering by a parent tag (`errands`) includes its nested tags. A
tag can be put on hold (`POST /api/v1/tags/hold` with
`{"key": "errands", "hold": true}`, or Pause on the Contexts page): tasks
carrying it, or a tag nested under it, drop out of the available / next
actions views until it is resumed (`"hold": false`).
