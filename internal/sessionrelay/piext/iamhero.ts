// iamhero-pi-extension version 7
/**
 * iamhero extension for Pi: lets the iamhero runner on this machine bring
 * the owner's messages from Hero into this Pi session and take the answer
 * back. Installed by `iamhero pi install`.
 *
 * How it works: on session_start the extension listens on a unix socket
 * in ~/.config/iamhero/pi (a folder only this user can open) and writes
 * <pid>.json next to it with the session id, folder and state. The runner
 * finds that file, connects, and sends one JSON line per message:
 *   {"id":"<hub message id>","sessionId":"<Pi session id>","text":"...",
 *    "deliverAs":"followUp"|"steer"}
 * The extension refuses it when sessionId is not the session this process
 * runs now (after /new or /resume), and answers a repeated id with
 * {"ok":true,"dup":true} without sending the text again. Otherwise it
 * answers {"ok":true} once Pi took the text (a new turn when idle; when
 * busy a follow-up after the current run, or a steer into it) or
 * {"ok":false,"error":"..."}, keeps the connection open and, when Pi
 * settles, writes {"id","sessionId","reply"}: the last assistant text that
 * followed THIS message's own prompt, on the connection that delivered it.
 * The runner restarts with every update, while a run goes on. It then asks
 * with {"id","sessionId","await":true} for the answer to a message this process
 * took before: {"ok":true}, then the same answer line, at once when the run is
 * over, else when Pi settles. {"ok":false,"error":"no answer"} means none comes.
 * A frame {"ping":true} is answered {"ok":true,"version":2,"extVersion":5,"sessionId":...}:
 * version is the socket protocol, extVersion the version of this file (the
 * header above), so `iamhero doctor` can tell a Pi that still runs an older
 * file and needs /reload.
 *
 * No Hero token is here: the runner holds it. Without a runner nothing
 * waits: the socket just listens. Nothing is logged to the session.
 *
 * Hooks: like Claude Code's hook, the extension reports the session's
 * activity to Hero by running `~/.local/bin/iamhero hook` (which reads the
 * token from the iamhero token file) with a Claude-shaped event on stdin:
 * input → UserPromptSubmit, each finished tool → PostToolUse (tool name and
 * arguments, so `mcp__iamhero__claim_task` binds the session to the task),
 * agent_settled → Stop. Stop also names Pi's session file: the hook reads the
 * token counts from it, never the text. The session id is "pi-<Pi session id>", the same
 * one the runner announces. Fire and forget: a missing binary or a failed
 * post never slows Pi down.
 */
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { spawn } from "node:child_process";
import * as fs from "node:fs";
import * as net from "node:net";
import * as os from "node:os";
import * as path from "node:path";

const dir = path.join(os.homedir(), ".config", "iamhero", "pi");
const maxLine = 64 * 1024;
// Must equal the version in the first line; a Go test checks it.
const extVersion = 7;
const allowFile = path.join(os.homedir(), ".config", "iamhero", "pi-allow");

// folderAllowed mirrors the runner's allowlist check (whole path elements,
// subfolders included, empty or missing list = nothing). It is read on every
// call so `iamhero pi disallow` works at once. The Go side of `iamhero hook`
// checks again; this only saves spawning a process for a folder that is out.
const folderAllowed = (cwd: unknown): boolean => {
	if (typeof cwd !== "string" || !path.isAbsolute(cwd)) return false;
	let text = "";
	try {
		text = fs.readFileSync(allowFile, "utf8");
	} catch {
		return false;
	}
	const c = path.normalize(cwd).replace(/\/+$/, "") || "/";
	for (const raw of text.split("\n")) {
		const line = raw.trim();
		if (line === "" || line.startsWith("#") || !path.isAbsolute(line)) continue;
		const a = path.normalize(line).replace(/\/+$/, "") || "/";
		if (c === a || a === "/" || c.startsWith(a + "/")) return true;
	}
	return false;
};

export default function (pi: ExtensionAPI) {
	let server: net.Server | undefined;
	let info: Record<string, unknown> = {};
	let busy = false;
	// Hub message ids taken already (bounded): a repeat is not sent twice.
	const seen = new Set<string>();
	// Answer text per hub message id, filled from the finished runs.
	let answers = new Map<string, string>();
	// Connections by hub message id, waiting for their own answer.
	let waiting = new Map<string, net.Socket>();
	// Ids taken in the runs that have not settled yet.
	let open = new Set<string>();
	// The last answers (bounded), for a runner that was away when Pi settled.
	let kept = new Map<string, string>();
	// The runner appends "\n\n(hero-msg:<id>)" as the very end of the text it
	// sends. Only that trailing marker counts: a marker quoted inside the
	// message body is the sender's text, not our binding.
	const marker = /\n\n\(hero-msg:([A-Za-z0-9_-]+)\)\s*$/;

	const file = () => path.join(dir, `${process.pid}.json`);
	const sock = () => path.join(dir, `${process.pid}.sock`);

	const writeInfo = () => {
		try {
			fs.writeFileSync(file(), JSON.stringify({ ...info, busy }), { mode: 0o600 });
		} catch {
			// The runner then simply does not see this session.
		}
	};

	const stop = () => {
		for (const c of waiting.values()) c.end();
		waiting = new Map();
		answers = new Map();
		open = new Set();
		kept = new Map();
		server?.close();
		server = undefined;
		for (const f of [file(), sock()]) {
			try {
				fs.unlinkSync(f);
			} catch {
				// already gone
			}
		}
	};

	const answerLine = (id: string, reply: string) => JSON.stringify({ id, sessionId: info.sessionId, reply }) + "\n";

	const wait = (id: string, conn: net.Socket) => {
		waiting.set(id, conn);
		conn.on("close", () => {
			if (waiting.get(id) === conn) waiting.delete(id);
		});
	};

	pi.on("session_start", async (_event, ctx) => {
		stop();
		fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
		fs.chmodSync(dir, 0o700);
		info = {
			pid: process.pid,
			sessionId: ctx.sessionManager.getSessionId(),
			cwd: ctx.cwd ?? process.cwd(),
			protocol: 1,
		};
		busy = !ctx.isIdle();
		try {
			fs.unlinkSync(sock());
		} catch {
			// no stale socket
		}
		server = net.createServer((conn) => {
			let buf = "";
			conn.setEncoding("utf8");
			conn.on("data", (chunk: string) => {
				buf += chunk;
				if (buf.length > maxLine) {
					conn.destroy();
					return;
				}
				const nl = buf.indexOf("\n");
				if (nl < 0) return;
				const line = buf.slice(0, nl);
				buf = "";
				let msg: { id?: string; sessionId?: string; text?: string; deliverAs?: string; ping?: boolean; await?: boolean };
				try {
					msg = JSON.parse(line);
				} catch {
					conn.end(JSON.stringify({ ok: false, error: "bad json" }) + "\n");
					return;
				}
				if (msg.ping) {
					conn.end(JSON.stringify({ ok: true, version: 2, extVersion, sessionId: info.sessionId }) + "\n");
					return;
				}
				if (typeof msg.id !== "string" || msg.id === "") {
					conn.end(JSON.stringify({ ok: false, error: "no id" }) + "\n");
					return;
				}
				if (msg.sessionId !== info.sessionId) {
					conn.end(JSON.stringify({ ok: false, error: "session changed" }) + "\n");
					return;
				}
				if (msg.await) {
					const reply = kept.get(msg.id);
					if (reply) {
						conn.end(JSON.stringify({ ok: true }) + "\n" + answerLine(msg.id, reply));
					} else if (open.has(msg.id)) {
						conn.write(JSON.stringify({ ok: true }) + "\n");
						wait(msg.id, conn);
					} else {
						conn.end(JSON.stringify({ ok: false, error: "no answer" }) + "\n");
					}
					return;
				}
				if (seen.has(msg.id)) {
					conn.end(JSON.stringify({ ok: true, dup: true }) + "\n");
					return;
				}
				if (typeof msg.text !== "string" || msg.text === "") {
					conn.end(JSON.stringify({ ok: false, error: "no text" }) + "\n");
					return;
				}
				try {
					if (ctx.isIdle()) {
						pi.sendUserMessage(msg.text);
					} else {
						// Busy: queue after the current run unless the sender
						// asked to steer into it.
						pi.sendUserMessage(msg.text, { deliverAs: msg.deliverAs === "steer" ? "steer" : "followUp" });
					}
				} catch (e) {
					conn.end(JSON.stringify({ ok: false, error: String(e) }) + "\n");
					return;
				}
				seen.add(msg.id);
				if (seen.size > 500) seen.delete(seen.values().next().value as string);
				open.add(msg.id);
				conn.write(JSON.stringify({ ok: true }) + "\n");
				wait(msg.id, conn);
			});
			conn.on("error", () => conn.destroy());
		});
		server.on("error", () => stop());
		server.listen(sock(), () => {
			try {
				fs.chmodSync(sock(), 0o600);
			} catch {
				// the folder is 0700 anyway
			}
			writeInfo();
		});
	});

	// hook runs `iamhero hook` detached with one event; errors are ignored.
	const hookBin = path.join(os.homedir(), ".local", "bin", "iamhero");
	const hook = (event: string, extra: Record<string, unknown> = {}) => {
		if (!info?.sessionId || !folderAllowed(info.cwd) || !fs.existsSync(hookBin)) return;
		try {
			const child = spawn(hookBin, ["hook"], { detached: true, stdio: ["pipe", "ignore", "ignore"] });
			child.on("error", () => {});
			child.stdin?.on("error", () => {});
			child.stdin?.end(JSON.stringify({ session_id: "pi-" + info.sessionId, hook_event_name: event, cwd: info.cwd, ...extra }));
			child.unref();
		} catch {
			// reporting activity must never break the session
		}
	};

	pi.on("input", async (event) => {
		hook("UserPromptSubmit", { prompt: String((event as { text?: unknown }).text ?? "").slice(0, 2000) });
	});

	pi.on("tool_execution_end", async (event) => {
		const e = event as { toolName?: string; args?: unknown; isError?: boolean };
		hook("PostToolUse", {
			tool_name: e.toolName ?? "",
			tool_input: e.args ?? {},
			tool_response: e.isError ? { is_error: true } : {},
		});
	});

	pi.on("agent_start", async () => {
		busy = true;
		writeInfo();
	});

	pi.on("agent_end", async (event) => {
		// Walk the run: a user message carrying a hub marker starts that
		// request's answer; the last assistant text after it is the answer.
		let current = "";
		for (const m of (event as { messages?: any[] }).messages ?? []) {
			if (m?.role === "user") {
				// The id must also be one a frame brought in this run: a
				// marker that matches the shape but names no request of ours
				// binds nothing.
				const id = marker.exec(textOf(m.content))?.[1] ?? "";
				current = seen.has(id) ? id : "";
			} else if (m?.role === "assistant" && current) {
				const text = textOf(m.content).trim();
				if (text) answers.set(current, text);
			}
		}
	});

	pi.on("agent_settled", async (_event, ctx) => {
		// undefined for a session Pi does not save: then nothing is read.
		hook("Stop", { transcript_path: ctx.sessionManager.getSessionFile() });
		busy = false;
		writeInfo();
		// Each waiting connection gets only the answer to its own request.
		for (const [id, c] of waiting) {
			const reply = answers.get(id);
			c.end(reply ? answerLine(id, reply) : undefined);
		}
		for (const [id, reply] of answers) {
			kept.set(id, reply);
			if (kept.size > 50) kept.delete(kept.keys().next().value as string);
		}
		open = new Set();
		waiting = new Map();
		answers = new Map();
	});

	pi.on("session_shutdown", async () => {
		stop();
	});
}

// textOf joins the text parts of a message content (a string or parts).
function textOf(content: unknown): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return content
		.filter((p: any) => p?.type === "text" && typeof p.text === "string")
		.map((p: any) => p.text)
		.join("");
}
