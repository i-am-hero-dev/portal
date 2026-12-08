"""Tests for iamhero_transcript.py. Run: python3 -m unittest discover -s scripts/claude-hook"""
import gzip
import importlib.util
import json
import os
import tempfile
import unittest

spec = importlib.util.spec_from_file_location(
    "iamhero_transcript", os.path.join(os.path.dirname(__file__), "iamhero_transcript.py"))
tr = importlib.util.module_from_spec(spec)
spec.loader.exec_module(tr)


def rec(kind, ts, content, **extra):
    return dict({"type": kind, "timestamp": ts, "message": {"role": kind, "content": content}}, **extra)


class TurnsTest(unittest.TestCase):
    caps = (tr.MAX_TEXT, tr.MAX_INPUT)

    def turns(self, records):
        return tr.turns_of(records, self.caps)

    def test_prompt_answer_and_tool_call(self):
        got = self.turns([
            rec("user", "2026-01-01T10:00:00Z", "fix the bug"),
            rec("assistant", "2026-01-01T10:00:05Z", [
                {"type": "thinking", "thinking": "secret thoughts"},
                {"type": "text", "text": "Looking."},
                {"type": "tool_use", "id": "t1", "name": "Bash", "input": {"command": "go test ./..."}},
            ]),
        ])
        self.assertEqual([t["role"] for t in got], ["user", "assistant", "tool"])
        self.assertEqual(got[1]["text"], "Looking.")
        self.assertEqual(got[2]["tool"], "Bash")
        self.assertEqual(json.loads(got[2]["input"]), {"command": "go test ./..."})
        self.assertNotIn("secret thoughts", json.dumps(got))

    def test_tool_results_meta_and_reminders_are_dropped(self):
        got = self.turns([
            rec("user", "2026-01-01T10:00:00Z", [{"type": "tool_result", "tool_use_id": "t1", "content": "OUTPUT"}]),
            rec("user", "2026-01-01T10:00:01Z", "caveat", isMeta=True),
            rec("user", "2026-01-01T10:00:02Z", "<local-command-stdout>x</local-command-stdout>"),
            rec("user", "2026-01-01T10:00:03Z", [{"type": "text", "text": "do it\n<system-reminder>noise</system-reminder>"}]),
            {"type": "system", "timestamp": "2026-01-01T10:00:04Z"},
            {"type": "attachment", "timestamp": "2026-01-01T10:00:05Z"},
        ])
        self.assertEqual(len(got), 1)
        self.assertEqual(got[0]["text"], "do it")
        self.assertNotIn("OUTPUT", json.dumps(got))

    def test_failed_tool_call_is_flagged(self):
        got = self.turns([
            rec("assistant", "2026-01-01T10:00:00Z", [{"type": "tool_use", "id": "t1", "name": "Bash", "input": {}}]),
            rec("user", "2026-01-01T10:00:01Z", [{"type": "tool_result", "tool_use_id": "t1", "is_error": True, "content": "x"}]),
        ])
        self.assertTrue(got[0]["error"])

    def test_sidechain_is_marked(self):
        got = self.turns([rec("assistant", "2026-01-01T10:00:00Z", "hi", isSidechain=True)])
        self.assertTrue(got[0]["sidechain"])


class RedactionTest(unittest.TestCase):
    def test_text_and_tool_input_are_redacted(self):
        secret_cases = [
            "token=abc123def", "password: hunter2", "sk-" + "a" * 20, "ghp_" + "b" * 25,
            "ihr_" + "c" * 20, "AKIA" + "D" * 16, "xoxb-1234567890-abc",
            "-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----",
            "Authorization: Bearer abcdef123456",
        ]
        for s in secret_cases:
            with self.subTest(s=s):
                self.assertEqual(tr.redact("before " + s + " after").split()[0], "before")
                self.assertIn("[REDACTED]", tr.redact("before " + s + " after"))
                self.assertNotIn("MIIE", tr.redact(s))
                self.assertNotIn("abcdef123456", tr.redact(s))

    def test_json_style_secret_in_tool_input(self):
        got = tr.turns_of([rec("assistant", "2026-01-01T10:00:00Z", [{
            "type": "tool_use", "id": "t", "name": "Bash",
            "input": {"command": "curl -H 'Authorization: Bearer abcdef123456' x", "api_key": "plain-value",
                      "nested": {"password": "pw"}},
        }])], (tr.MAX_TEXT, tr.MAX_INPUT))
        blob = got[0]["input"]
        for leak in ("abcdef123456", "plain-value", '"pw"'):
            self.assertNotIn(leak, blob)
        self.assertEqual(json.loads(blob)["api_key"], "[REDACTED]")  # still valid JSON

    def test_fields_are_capped(self):
        got = tr.turns_of([rec("user", "2026-01-01T10:00:00Z", "x" * (tr.MAX_TEXT + 500))], (tr.MAX_TEXT, tr.MAX_INPUT))
        self.assertTrue(got[0]["text"].endswith("…[truncated]"))
        self.assertLessEqual(len(got[0]["text"]), tr.MAX_TEXT + 20)


class RunTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.main = os.path.join(self.dir.name, "sess1.jsonl")
        self.out = os.path.join(self.dir.name, "out.gz")
        self.state = os.path.join(self.dir.name, "state")
        self.hook = {"session_id": "sess1", "hook_event_name": "Stop", "transcript_path": self.main, "cwd": self.dir.name}

    def write(self, path, records, tail=""):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write("".join(json.dumps(r) + "\n" for r in records) + tail)

    def sent(self):
        with gzip.open(self.out, "rb") as f:
            return json.loads(f.read())

    def test_main_and_subagent_files_merge_in_time_order(self):
        self.write(self.main, [rec("user", "2026-01-01T10:00:00Z", "go"), rec("assistant", "2026-01-01T10:00:30Z", "done")],
                   tail='{"half written')
        self.write(os.path.join(self.dir.name, "sess1", "subagents", "agent-a1.jsonl"),
                   [rec("assistant", "2026-01-01T10:00:10Z", "sub work", isSidechain=True)])
        self.assertTrue(tr.run(self.hook, self.out, self.state, self.dir.name))
        body = self.sent()
        self.assertEqual(body["session_id"], "sess1")
        self.assertEqual([t["text"] for t in body["turns"]], ["go", "sub work", "done"])
        self.assertTrue(body["turns"][1]["sidechain"])

    def test_unchanged_files_are_not_sent_again(self):
        self.write(self.main, [rec("user", "2026-01-01T10:00:00Z", "go")])
        self.assertTrue(tr.run(self.hook, self.out, self.state, self.dir.name))
        with open(self.out + ".sig") as f, open(self.state, "w") as s:
            s.write(f.read())  # what the shell does after a successful POST
        os.remove(self.out)
        self.assertFalse(tr.run(self.hook, self.out, self.state, self.dir.name))
        self.write(self.main, [rec("user", "2026-01-01T10:00:00Z", "go"), rec("user", "2026-01-01T10:01:00Z", "more")])
        self.assertTrue(tr.run(self.hook, self.out, self.state, self.dir.name))
        self.assertEqual(len(self.sent()["turns"]), 2)

    def test_only_stop_events_with_a_file_are_sent(self):
        self.write(self.main, [rec("user", "2026-01-01T10:00:00Z", "go")])
        self.assertFalse(tr.run(dict(self.hook, hook_event_name="PostToolUse"), self.out, self.state, self.dir.name))
        self.assertTrue(tr.run(dict(self.hook, hook_event_name="SubagentStop"), self.out, self.state, self.dir.name))
        self.assertFalse(tr.run(dict(self.hook, transcript_path="/nonexistent.jsonl"), self.out, self.state, self.dir.name))

    def test_only_the_newest_turns_are_kept(self):
        # one turn per minute, so the timestamps stay in order across days
        recs = [rec("user", "2026-01-%02dT%02d:%02d:00Z" % (1 + i // 1440, (i % 1440) // 60, i % 60), "m%d" % i)
                for i in range(tr.MAX_TURNS + 10)]
        self.write(self.main, recs)
        self.assertTrue(tr.run(self.hook, self.out, self.state, self.dir.name))
        body = self.sent()
        self.assertEqual(len(body["turns"]), tr.MAX_TURNS)
        self.assertEqual(body["dropped_turns"], 10)
        self.assertEqual(body["turns"][0]["text"], "m10")


if __name__ == "__main__":
    unittest.main()
