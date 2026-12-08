# iamhero Claude Code hook

`iamhero-hook.sh` posts Claude Code hook events to iamhero
(`POST /api/v1/agent-events`). iamhero then knows a session is alive and,
once the agent calls `claim_task`, which task it works on. The agent does not
have to remember to report anything.

The script never blocks or breaks a session: no stdout, always exit 0,
`curl --max-time 3` in the background, silent when there is no token.

## 1. Token

1. Sign in to iamhero, open Settings > API tokens, create a token
   (name "claude hook", actor type agent, scope `tasks:write`; restrict
   areas if this machine should only see some areas).
2. Save it on the machine, outside any repo:

   ```sh
   mkdir -p ~/.config/iamhero && chmod 700 ~/.config/iamhero
   printf '%s\n' 'ihr_...' > ~/.config/iamhero/hook-token
   chmod 600 ~/.config/iamhero/hook-token
   ```

   Or export `IAMHERO_HOOK_TOKEN` instead. The token is never read from the repo.

Optional environment: `IAMHERO_URL` (default `https://iamhero.dev`),
`IAMHERO_MACHINE` (default `hostname -s`), `IAMHERO_HOOK_DISABLED=1` (off).

## 2. Install

Per repo: `.claude/settings.json` of this repo already registers the hook
for SessionStart, UserPromptSubmit, PostToolUse (matcher `*`), Stop and
SessionEnd. For another repo, copy the script and add the same entries with
`"$CLAUDE_PROJECT_DIR"/scripts/claude-hook/iamhero-hook.sh`.

For all repos, put this in `~/.claude/settings.json` (merge with existing
`hooks`; use the real absolute path):

```json
{
  "hooks": {
    "SessionStart":     [{ "hooks": [{ "type": "command", "command": "/ABSOLUTE/PATH/iamhero.dev/scripts/claude-hook/iamhero-hook.sh" }] }],
    "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "/ABSOLUTE/PATH/iamhero.dev/scripts/claude-hook/iamhero-hook.sh" }] }],
    "PostToolUse":      [{ "matcher": "*", "hooks": [{ "type": "command", "command": "/ABSOLUTE/PATH/iamhero.dev/scripts/claude-hook/iamhero-hook.sh" }] }],
    "Stop":             [{ "hooks": [{ "type": "command", "command": "/ABSOLUTE/PATH/iamhero.dev/scripts/claude-hook/iamhero-hook.sh" }] }],
    "SessionEnd":       [{ "hooks": [{ "type": "command", "command": "/ABSOLUTE/PATH/iamhero.dev/scripts/claude-hook/iamhero-hook.sh" }] }]
  }
}
```

With the global hook every session of the machine is sent, in any repo.
To tell iamhero which repo belongs to which project, open the project page
and add a rule in the "Agent routing" panel: a git remote
(`github.com/owner/repo`, any ssh/https form) or an absolute directory
(`/Users/me/code/app`, matches everything below it). Events of matching
sessions are linked to the project; a task key of that project in the branch
name (`feature/HERO-33-x`) links them to the task too. Adding a rule also
links the unlinked events of the last 30 days, so you can add it after the
fact. Events of repos without a rule are kept 30 days and then dropped.

If both the global and the repo file register the hook, events are sent
twice; use one of them.

## What is sent

The full hook payload as Claude Code gives it: session id, event name, cwd,
transcript path, and for tool events the tool name, tool input and tool
response. Plus an `_iamhero` object (git remote, branch, HEAD, OS user) and
the `X-Machine` header. The owner decided to record everything.

Before sending, the script replaces obvious secrets (`api_key=`, `token=`,
`password=`, `sk-`, `ghp_`, `AKIA`, `xox*-`, `ihr_` tokens, PEM private
keys) with `[REDACTED]` and cuts every string at 16 KB. This is a safety net,
not a guarantee: file contents and command output can hold other secrets.

Throttle: PostToolUse goes out at most once per session per 30 s (state in
`$TMPDIR/iamhero-hook-<session>.ts`), except `claim_task` and `release_task`.
SessionStart, UserPromptSubmit, Stop and SessionEnd are always sent.

## Session transcript (Stop / SubagentStop)

On Stop and SubagentStop the script also uploads the session transcript so
the owner can read what the agent did on a task, without the original
session (`POST /api/v1/agent-sessions/transcript`, task page "Sessions" tab,
MCP `list_task_sessions` / `get_session_transcript`).

`iamhero_transcript.py` (python3, standard library; same folder as the hook,
tests: `make test-hook`) reads `transcript_path` and the subagent files next
to it and builds a compact body: the person's prompts, the agent's text and
every tool call WITH its parameters. Tool output, thinking and system
records are dropped. Secrets are redacted (same list as above, and any tool
parameter named like `token`, `password`, `api_key`, `authorization`); text
is cut at 16 KB, tool parameters at 8 KB, at most the newest 4000 turns are
sent. The body is gzipped (`Content-Encoding: gzip`, 8 MB limit after
decompression) and posted in the background; nothing is printed.

The server upserts by session id, so every Stop just refreshes the record.
The script skips the upload when the transcript files did not grow since the
last successful one (state in `$TMPDIR/iamhero-transcript-<session>.sig`).

A session that works on several tasks one after another (claim A, release A,
claim B...) is linked to each of them; a task shows only the turns made
while the session was bound to it, with a "whole session" switch.

Register the `SubagentStop` event in your hooks settings too (this repo's
`.claude/settings.json` already does).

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
echo '{"session_id":"test","hook_event_name":"SessionStart"}' | ./scripts/claude-hook/iamhero-hook.sh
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
