#!/usr/bin/env bash
# Claude Code hook -> POST to iamhero /api/v1/agent-events.
#
# Tells iamhero that a Claude Code session is alive, so a task the agent has
# claimed shows "agent active" without the agent calling tools for it.
#
# Rules this script keeps (they protect the Claude session):
#   - it prints to stdout ONLY the hook JSON with messages from iamhero
#     (owner comments, pauses on the claimed task; HERO-93) — Claude Code
#     adds that to the model context; nothing else ever goes to stdout;
#   - it MUST always exit 0 and never block: the request runs in the
#     background with a 3 s limit;
#   - no token -> exit 0 silently.
#
# Configuration (environment):
#   IAMHERO_HOOK_TOKEN     API token (or the file ~/.config/iamhero/hook-token)
#   IAMHERO_URL            default https://iamhero.dev
#   IAMHERO_MACHINE        label of this computer, default `hostname -s`
#   IAMHERO_HOOK_DISABLED  set to 1 to switch the hook off
#
# On Stop / SubagentStop it also uploads the session transcript
# (iamhero_transcript.py builds the compact, redacted body), in the background.
set -u
trap 'exit 0' ERR

if [[ "${IAMHERO_HOOK_DISABLED:-0}" == "1" ]]; then
    exit 0
fi

TOKEN="${IAMHERO_HOOK_TOKEN:-}"
if [[ -z "$TOKEN" && -r "$HOME/.config/iamhero/hook-token" ]]; then
    TOKEN="$(head -n 1 "$HOME/.config/iamhero/hook-token" 2>/dev/null | tr -d '[:space:]')"
fi
# A token is [A-Za-z0-9_.-]; anything else would break the curl config below.
if [[ -z "$TOKEN" || ! "$TOKEN" =~ ^[A-Za-z0-9_.-]+$ ]]; then
    exit 0
fi

BASE_URL="${IAMHERO_URL:-https://iamhero.dev}"
URL="$BASE_URL/api/v1/agent-events"
TRANSCRIPT_URL="$BASE_URL/api/v1/agent-sessions/transcript"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" 2>/dev/null && pwd)"
MACHINE="${IAMHERO_MACHINE:-$(hostname -s 2>/dev/null || echo unknown)}"
# Header values must be one line without control characters.
MACHINE="$(printf '%s' "$MACHINE" | tr -d '\r\n' | cut -c1-64)"

PAYLOAD="$(cat 2>/dev/null || true)"
if [[ -z "$PAYLOAD" ]]; then
    exit 0
fi

# Stop / SubagentStop: upload the session transcript. Everything runs in a
# background subshell (parsing a big transcript takes a moment and Stop hooks
# block the session), with all output discarded.
#   - iamhero_transcript.py writes the gzipped body to $OUT, and its
#     signature to $OUT.sig; it writes nothing when the transcript files did
#     not grow since the last successful upload (signature in $STATE_FILE);
#   - only after a 2xx answer the signature becomes the new state, so a failed
#     upload is retried on the next Stop.
send_transcript() {
    local tmp state
    tmp="$(umask 077; mktemp "${TMPDIR:-/tmp}/iamhero-transcript.XXXXXX" 2>/dev/null)" || return 0
    # Session ids are UUIDs; anything else is made safe for a file name.
    state="${TMPDIR:-/tmp}/iamhero-transcript-$(printf '%s' "$SESSION_ID" | tr -c 'A-Za-z0-9_-' '_' | cut -c1-100).sig"
    (
        printf '%s' "$PAYLOAD" | OUT="$tmp" STATE_FILE="$state" CWD="${CLAUDE_PROJECT_DIR:-$PWD}" \
            python3 -I "$SCRIPT_DIR/iamhero_transcript.py"
        if [[ -s "$tmp" ]] && curl -s -f -X POST --max-time 30 \
            -K <(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN") \
            -H "Content-Type: application/json" \
            -H "Content-Encoding: gzip" \
            -H "X-Machine: $MACHINE" \
            --data-binary @"$tmp" \
            "$TRANSCRIPT_URL"; then
            mv -f "$tmp.sig" "$state"
        fi
        rm -f "$tmp" "$tmp.sig"
    ) >/dev/null 2>&1 </dev/null &
    disown 2>/dev/null || true
}

if [[ -f "$SCRIPT_DIR/iamhero_transcript.py" ]] &&
    [[ "$PAYLOAD" =~ \"hook_event_name\"[[:space:]]*:[[:space:]]*\"(Stop|SubagentStop)\" ]] &&
    [[ "$PAYLOAD" =~ \"session_id\"[[:space:]]*:[[:space:]]*\"([^\"]+)\" ]]; then
    SESSION_ID="${BASH_REMATCH[1]}"
    send_transcript
fi

# One python pass: decide whether to send (throttle), add git context,
# redact secrets, cap field sizes, print the request body. The payload is
# read from stdin (not argv) to avoid "argument list too long" and quoting
# problems. Prints nothing when the event must not be sent.
BODY="$(
    CWD="${CLAUDE_PROJECT_DIR:-$PWD}" \
        STATE_DIR="${TMPDIR:-/tmp}" \
        python3 -c '
import json, os, re, subprocess, sys, time

try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(0)
if not isinstance(data, dict):
    sys.exit(0)

session = str(data.get("session_id") or "")
event = data.get("hook_event_name")
tool = data.get("tool_name") or ""
if not session:
    sys.exit(0)

# Throttle: PostToolUse fires after every tool call. Send at most one per
# session per 30 s, except claim/release, which change the task binding.
# SessionStart, UserPromptSubmit, Stop and SessionEnd are always sent.
THROTTLE_SECONDS = 30
ALWAYS_TOOLS = ("mcp__iamhero__claim_task", "mcp__iamhero__release_task")
state = os.path.join(
    os.environ.get("STATE_DIR", "/tmp"),
    "iamhero-hook-" + re.sub(r"[^A-Za-z0-9_-]", "_", session)[:100] + ".ts",
)
if event == "PostToolUse" and tool not in ALWAYS_TOOLS:
    try:
        if time.time() - os.path.getmtime(state) < THROTTLE_SECONDS:
            sys.exit(0)
    except OSError:
        pass  # no state file yet: first event of the session
try:
    with open(state, "w"):
        pass
except OSError:
    pass  # cannot write the state: send anyway, never fail the hook

# Obvious secrets are replaced before the payload leaves this computer.
SECRET = re.compile(
    r"(?i)(api[_-]?key|secret|token|password|passwd|bearer)\s*[:=]\s*\S+"
    r"|sk-[A-Za-z0-9]{16,}"
    r"|ghp_[A-Za-z0-9]{20,}"
    r"|github_pat_[A-Za-z0-9_]{20,}"
    r"|AKIA[0-9A-Z]{16}"
    r"|xox[baprs]-[A-Za-z0-9-]{10,}"
    r"|ihr_[A-Za-z0-9]{16,}"
    r"|-----BEGIN[ A-Z]+PRIVATE KEY-----[\s\S]*?-----END[ A-Z]+PRIVATE KEY-----"
)

def clean(v, cap):
    """Redact strings and cut long ones, recursively."""
    if isinstance(v, str):
        v = SECRET.sub("[REDACTED]", v)
        return v[:cap] + "…[truncated]" if len(v) > cap else v
    if isinstance(v, list):
        return [clean(x, cap) for x in v]
    if isinstance(v, dict):
        return {k: clean(x, cap) for k, x in v.items()}
    return v

def git(*args):
    try:
        return subprocess.run(
            ["git", "-C", os.environ["CWD"], *args],
            capture_output=True, text=True, timeout=2,
        ).stdout.strip()
    except Exception:
        return ""

data["_iamhero"] = {
    "git_remote": git("remote", "get-url", "origin"),
    "git_branch": git("rev-parse", "--abbrev-ref", "HEAD"),
    "git_head": git("rev-parse", "HEAD"),
    "os_user": os.environ.get("USER", ""),
}

# 16 KB per string; if the whole body is still near the 256 KB server cap,
# cut harder instead of losing the event.
for cap in (16 * 1024, 4 * 1024, 1024):
    body = json.dumps(clean(data, cap), ensure_ascii=False)
    if len(body.encode("utf-8")) < 240 * 1024:
        break
print(body)
' <<<"$PAYLOAD" 2>/dev/null
)"
# Fire and forget. The token goes through a curl config on a pipe, not the
# command line, so it does not show in `ps`. All output is discarded.
# An empty BODY means the event is throttled: nothing is sent, but the
# message check below still runs (it has its own throttle).
if [[ -n "$BODY" ]]; then
    (
        printf '%s' "$BODY" | curl -s -X POST \
            --max-time 3 \
            -K <(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN") \
            -H "Content-Type: application/json" \
            -H "X-Machine: $MACHINE" \
            --data-binary @- \
            "$URL"
    ) >/dev/null 2>&1 </dev/null &
    disown 2>/dev/null || true
fi

# Messages for the agent (HERO-93): on UserPromptSubmit and PostToolUse ask
# iamhero for pending messages of this session's claimed task and hand them
# to the model as additionalContext. Synchronous but short (2 s cap); a
# PostToolUse asks at most every 15 s per session. Any failure prints
# nothing. The server acks what it returns, so a message is shown once.
deliver_messages() {
    local event="$1" sid="$2" state resp
    state="${TMPDIR:-/tmp}/iamhero-msgs-$(printf '%s' "$sid" | tr -c 'A-Za-z0-9_-' '_' | cut -c1-100).ts"
    if [[ "$event" == "PostToolUse" && -f "$state" ]] &&
        (( $(date +%s) - $(stat -f %m "$state" 2>/dev/null || stat -c %Y "$state" 2>/dev/null || echo 0) < 15 )); then
        return 0
    fi
    : >"$state" 2>/dev/null || true
    resp="$(curl -s -f -G --max-time 2 \
        -K <(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN") \
        --data-urlencode "session_id=$sid" \
        "$BASE_URL/api/v1/agent-messages" 2>/dev/null)" || return 0
    EVENT="$event" python3 -I -c '
import json, os, sys
try:
    ctx = json.load(sys.stdin).get("context") or ""
except Exception:
    sys.exit(0)
if ctx:
    print(json.dumps({"hookSpecificOutput": {"hookEventName": os.environ["EVENT"], "additionalContext": ctx}}))
' <<<"$resp" 2>/dev/null || true
}

if [[ "$PAYLOAD" =~ \"hook_event_name\"[[:space:]]*:[[:space:]]*\"(UserPromptSubmit|PostToolUse)\" ]]; then
    EVENT_NAME="${BASH_REMATCH[1]}"
    if [[ "$PAYLOAD" =~ \"session_id\"[[:space:]]*:[[:space:]]*\"([^\"]+)\" ]]; then
        deliver_messages "$EVENT_NAME" "${BASH_REMATCH[1]}"
    fi
fi

exit 0
