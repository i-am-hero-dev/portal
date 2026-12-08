#!/usr/bin/env python3
"""Build the compact session transcript that iamhero-hook.sh uploads on
Stop / SubagentStop (POST /api/v1/agent-sessions/transcript).

Reads the hook JSON from stdin, parses the session's transcript file (JSONL)
plus the files of its subagents, and writes a gzipped JSON body to $OUT:
user prompts, assistant text and tool calls WITH parameters. Tool outputs,
thinking and system records are dropped (they are most of the file and may
hold secrets). Secrets are redacted and every field is capped.

Idempotent: the server upserts by session id, so re-sending the growing file
on every Stop just refreshes the record. When the files did not grow since
the last successful send, nothing is written (state file $STATE_FILE).

Never prints, never raises: any problem means "send nothing".
Standard library only.
"""
import glob
import gzip
import json
import os
import re
import subprocess
import sys

# Caps. The server applies the same ones again.
MAX_TEXT = 16 * 1024   # a prompt or an answer
MAX_INPUT = 8 * 1024   # tool parameters, as one JSON string
MAX_STRING_IN_INPUT = 4 * 1024
MAX_TURNS = 4000
MAX_BODY = 7 * 1024 * 1024  # the server refuses more than 8 MB decompressed

SECRET = re.compile(
    r"(?i)(api[_-]?key|secret|token|password|passwd|bearer)[\"']?\s*[:=]\s*\S+"
    r"|bearer\s+[A-Za-z0-9._~+/=-]{8,}"
    r"|sk-[A-Za-z0-9]{16,}"
    r"|ghp_[A-Za-z0-9]{20,}"
    r"|github_pat_[A-Za-z0-9_]{20,}"
    r"|AKIA[0-9A-Z]{16}"
    r"|xox[baprs]-[A-Za-z0-9-]{10,}"
    r"|ihr_[A-Za-z0-9]{16,}"
    r"|-----BEGIN[ A-Z]+PRIVATE KEY-----[\s\S]*?-----END[ A-Z]+PRIVATE KEY-----"
)
# A tool parameter named like this is a secret whatever its value looks like.
SECRET_KEY = re.compile(r"(?i)api[_-]?key|secret|token|password|passwd|authorization|bearer")
# Context Claude Code injects into prompts; it is not what the person typed.
REMINDER = re.compile(r"<system-reminder>[\s\S]*?</system-reminder>")


def redact(s):
    return SECRET.sub("[REDACTED]", s)


def cap(s, n):
    """Redact first (so a secret is never cut into something the pattern
    misses), then cut."""
    s = redact(s)
    return s[:n] + "…[truncated]" if len(s) > n else s


def clean_value(v, key=""):
    """Redact a tool parameter structure; keeps it valid JSON after the cut
    because strings are shortened one by one, not the dumped text."""
    if isinstance(v, str):
        if key and SECRET_KEY.search(key):
            return "[REDACTED]"
        return cap(v, MAX_STRING_IN_INPUT)
    if isinstance(v, list):
        return [clean_value(x) for x in v]
    if isinstance(v, dict):
        return {k: clean_value(x, str(k)) for k, x in v.items()}
    return v


def block_text(content):
    """The text of a message: a plain string or its text blocks."""
    if isinstance(content, str):
        parts = [content]
    elif isinstance(content, list):
        parts = [b.get("text", "") for b in content
                 if isinstance(b, dict) and b.get("type") == "text"]
    else:
        return ""
    return REMINDER.sub("", "\n".join(p for p in parts if isinstance(p, str))).strip()


def read_records(path):
    out = []
    try:
        with open(path, "rb") as f:
            for raw in f:
                try:
                    o = json.loads(raw)
                except Exception:
                    continue  # a half-written last line
                if isinstance(o, dict):
                    out.append(o)
    except OSError:
        pass
    return out


def tool_errors(records):
    """tool_use_id -> True for tool_result blocks that report an error;
    results arrive in later user messages."""
    errs = {}
    for o in records:
        msg = o.get("message")
        content = msg.get("content") if isinstance(msg, dict) else None
        if isinstance(content, list):
            for b in content:
                if isinstance(b, dict) and b.get("type") == "tool_result" and b.get("is_error"):
                    errs[b.get("tool_use_id")] = True
    return errs


def turns_of(records, caps):
    """Turns of one transcript file, in file order."""
    max_text, max_input = caps
    errs = tool_errors(records)
    turns = []
    for o in records:
        ts = o.get("timestamp")
        msg = o.get("message")
        if not isinstance(ts, str) or not isinstance(msg, dict):
            continue
        if o.get("type") not in ("user", "assistant") or o.get("isMeta") or o.get("isCompactSummary"):
            continue
        side = bool(o.get("isSidechain"))
        content = msg.get("content")
        role = msg.get("role")
        if role == "user":
            text = block_text(content)
            # Local command echoes and tool results are not prompts.
            if not text or text.startswith("<local-command"):
                continue
            turns.append(mk(ts, "user", side, text=cap(text, max_text)))
        elif role == "assistant":
            text = block_text(content)
            if text:
                turns.append(mk(ts, "assistant", side, text=cap(text, max_text)))
            for b in content if isinstance(content, list) else []:
                if isinstance(b, dict) and b.get("type") == "tool_use":
                    # clean_value already redacted every string; running the
                    # regex over the dumped JSON again would eat quotes and
                    # commas, so only cut it.
                    inp = json.dumps(clean_value(b.get("input") or {}), ensure_ascii=False)
                    if len(inp) > max_input:
                        inp = inp[:max_input] + "…[truncated]"
                    t = mk(ts, "tool", side, tool=str(b.get("name") or ""), input=inp)
                    if errs.get(b.get("id")):
                        t["error"] = True
                    turns.append(t)
    return turns


def mk(ts, role, side, **kw):
    t = {"at": ts, "role": role}
    t.update(kw)
    if side:
        t["sidechain"] = True
    return t


def transcript_files(main_path):
    """The main file and the subagent files that sit beside it
    (<session>/subagents/agent-*.jsonl)."""
    files = [main_path]
    stem = main_path[:-len(".jsonl")] if main_path.endswith(".jsonl") else main_path
    files += sorted(glob.glob(os.path.join(stem, "subagents", "agent-*.jsonl")))
    return files


def signature(files):
    """Changes whenever a file grows or a subagent file appears."""
    parts = []
    for f in files:
        try:
            parts.append("%s:%d" % (os.path.basename(f), os.path.getsize(f)))
        except OSError:
            pass
    return "|".join(parts)


def build_turns(files, caps):
    turns = []
    for f in files:
        turns += turns_of(read_records(f), caps)
    turns.sort(key=lambda t: t["at"])  # stable; ISO timestamps sort as text
    return turns


def build_body(hook, files, extra):
    """The request body as bytes, or None when there is nothing to send."""
    # Shrink the caps instead of failing when a huge session is near the limit.
    for caps in ((MAX_TEXT, MAX_INPUT), (4 * 1024, 2 * 1024), (1024, 512)):
        turns = build_turns(files, caps)
        dropped = max(len(turns) - MAX_TURNS, 0)
        turns = turns[dropped:]
        while True:
            body = json.dumps(dict(extra, session_id=hook["session_id"], event=hook.get("hook_event_name", ""),
                                   dropped_turns=dropped, turns=turns), ensure_ascii=False).encode("utf-8")
            if len(body) <= MAX_BODY or len(turns) <= 1:
                break
            cut = len(turns) // 4 or 1  # still too big: drop the oldest quarter
            dropped, turns = dropped + cut, turns[cut:]
        if len(body) <= MAX_BODY:
            return body if turns else None
    return None


def git(cwd, *args):
    try:
        return subprocess.run(["git", "-C", cwd, *args], capture_output=True, text=True, timeout=2).stdout.strip()
    except Exception:
        return ""


def run(hook, out, state_file, cwd):
    """Writes the gzipped body to `out` and its signature to out + '.sig'.
    Returns True when something was written."""
    if hook.get("hook_event_name") not in ("Stop", "SubagentStop"):
        return False
    session, path = hook.get("session_id"), hook.get("transcript_path")
    if not session or not isinstance(path, str) or not os.path.isfile(path):
        return False
    files = transcript_files(path)
    sig = signature(files)
    try:
        with open(state_file) as f:
            if f.read() == sig:
                return False  # nothing new since the last successful send
    except OSError:
        pass
    cwd = hook.get("cwd") or cwd
    body = build_body(hook, files, {
        "cwd": cwd,
        "git_remote": redact(git(cwd, "remote", "get-url", "origin")),
        "git_branch": git(cwd, "rev-parse", "--abbrev-ref", "HEAD"),
    })
    if body is None:
        return False
    with gzip.open(out, "wb") as gz:
        gz.write(body)
    with open(out + ".sig", "w") as f:
        f.write(sig)
    return True


def main():
    try:
        hook = json.load(sys.stdin)
        if isinstance(hook, dict):
            run(hook, os.environ["OUT"], os.environ["STATE_FILE"], os.environ.get("CWD", os.getcwd()))
    except Exception:
        pass  # a hook must never break the session
    return 0


if __name__ == "__main__":
    sys.exit(main())
