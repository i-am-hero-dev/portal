# iamhero Claude Code hook and channel

Claude Code connects to iamhero through the **iamhero plugin** (source:
`plugin/`, published to the public repo `i-am-hero-dev/marketplace` by
`make plugin-release`, which `make deploy` runs):

```bash
claude plugin marketplace add i-am-hero-dev/marketplace
claude plugin install iamhero@iamhero
# then in Claude Code: "set up iamhero" (skill iamhero-setup)
```

The plugin brings:
- the **hook**: `iamhero hook` (Go, `internal/hookcli`) for every session
  event. It posts the event to `POST /api/v1/agent-events` (iamhero knows the
  session is alive and, after `claim_task`, which task it works on) and
  uploads the transcript on Stop. It never blocks or breaks a session: no
  stdout, always exit 0, the network part runs in a detached child.
- the **channel**: `iamhero channel` (`internal/sessionchannel`), the only
  way messages from iamhero reach a session (pushed, wakes an idle session).
  The hook no longer delivers messages.
- the **MCP server** (https://iamhero.dev/mcp, token through a headers helper)
  and the skills `iamhero-setup`, `iamhero-work` and `iamhero-questions`.

The plugin's `scripts/iamhero-run` installs and updates the CLI in
`~/.local/bin/iamhero` (sha256 from `GET /api/v1/cli/latest`, on macOS also the
signing team), then runs it.

Token: `iamhero login` (a code approved on the "Connect a computer" page (/settings/hook-login, linked from Profile)) writes
`~/.config/iamhero/hook-token` (0600). `IAMHERO_HOOK_TOKEN` overrides it.
Optional environment: `IAMHERO_URL` (default `https://iamhero.dev`),
`IAMHERO_MACHINE` (default the short hostname), `IAMHERO_HOOK_DISABLED=1` (off).

Channel launch: `IAMHERO_CHANNEL=1 claude --channels plugin:iamhero@iamhero`,
with the plugin allowed in managed settings (`sudo iamhero setup allowlist`).

## What is sent

The full hook payload as Claude Code gives it: session id, event name, cwd,
transcript path, and for tool events the tool name, tool input and tool
response. Plus an `_iamhero` object (git remote, branch, HEAD, OS user) and
the `X-Machine` header. The owner decided to record everything.

Before sending, the hook replaces obvious secrets (`api_key=`, `token=`,
`password=`, `sk-`, `ghp_`, `AKIA`, `xox*-`, `ihr_` tokens, PEM private
keys) with `[REDACTED]` and cuts every string at 16 KB. This is a safety net,
not a guarantee: file contents and command output can hold other secrets.

Throttle: PostToolUse goes out at most once per session per 30 s (state in
`~/.cache/iamhero-hook/iamhero-hook-<session>.ts`), except `claim_task` and `release_task`.
SessionStart, UserPromptSubmit, Stop and SessionEnd are always sent.

## Session transcript (Stop / SubagentStop)

On Stop and SubagentStop the hook also uploads the session transcript so
the owner can read what the agent did on a task, without the original
session (`POST /api/v1/agent-sessions/transcript`, task page "Sessions" tab,
MCP `list_task_sessions` / `get_session_transcript`).

The hook (`internal/hookcli/transcript*.go`) reads `transcript_path` and the subagent files next
to it and builds a compact body: the person's prompts, the agent's text and
every tool call WITH its parameters. Tool output, thinking and system
records are dropped. Secrets are redacted (same list as above, and any tool
parameter named like `token`, `password`, `api_key`, `authorization`); text
is cut at 16 KB, tool parameters at 8 KB, at most the newest 4000 turns are
sent. The body is gzipped (`Content-Encoding: gzip`, 8 MB limit after
decompression) and posted in the background; nothing is printed.

The server upserts by session id, so every Stop just refreshes the record.
The hook skips the upload when the transcript files did not grow since the
last successful one (state in `~/.cache/iamhero-hook/iamhero-transcript-<session>.sig`).

A session that works on several tasks one after another (claim A, release A,
claim B...) is linked to each of them; a task shows only the turns made
while the session was bound to it, with a "whole session" switch.

## Retention

- A transcript of a session that never claimed a task is deleted 30 days
  after its last turn (TTL on `expireAt`); once the session has claimed any
  task it is kept.
- Events of a session that claimed a task (until `release_task` or
  SessionEnd) are linked to the task and kept forever.
- Events routed to a project by a rule but not to a task are also deleted
  after 30 days; a task key in the branch keeps the event.
- All other events are deleted after 30 days (MongoDB TTL on `expireAt`).
- A claim outside the token's areas is not an error: the events stay unlinked.

## Check it works

```sh
echo '{"session_id":"test","hook_event_name":"SessionStart"}' | ~/.local/bin/iamhero hook
```

prints nothing; the event shows up in `agent_events`. To debug, run the
`curl` yourself against `/api/v1/agent-events` (202 `{"stored":true}`).

## Fake agent data for UI checks (dev only)

To see the Agent tab, the Sessions tab, the liveness line and their
freshness dots without running a real agent:

```sh
make seed-agent TASK=HERO-1     # insert
make unseed-agent TASK=HERO-1   # remove again
```

`cmd/seedagent` writes, for that task, one bound session (last event now),
one open interval, 10 hook events (Bash with a long command, Edit with a long
path, `update_task`, a long Ukrainian prompt, Stop) and a transcript of 60
turns with a fenced code block. Every document has the session id
`seed-agent-<key>`, which is how `unseed-agent` finds it; running seed twice
replaces the previous seed. It refuses to run when `APP_ENV` is production or
`MONGO_URI` is not localhost. The task must already exist in the local
database. Seeding writes straight to MongoDB, so no live push is sent: the
cards show the data after a reload or a dot click.
