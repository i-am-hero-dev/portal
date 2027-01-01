// Runs the iamhero extension with a stand-in for Pi. Each stdin line is a
// command: "answer <text>" ends the run of the prompts so far.
import * as readline from "node:readline";

const { default: extension } = await import(process.argv[2]);
const on = {};
let prompts = [];
const ctx = {
	cwd: "/w/x",
	isIdle: () => prompts.length === 0,
	sessionManager: { getSessionId: () => "s1", getSessionFile: () => undefined },
};
extension({ on: (name, fn) => (on[name] = fn), sendUserMessage: (text) => prompts.push(text) });
await on.session_start({}, ctx);
for await (const line of readline.createInterface({ input: process.stdin })) {
	const text = line.replace(/^answer /, "");
	const messages = prompts.flatMap((p) => [
		{ role: "user", content: p },
		{ role: "assistant", content: [{ type: "text", text }] },
	]);
	prompts = [];
	await on.agent_end({ messages }, ctx);
	await on.agent_settled({}, ctx);
	console.log("settled");
}
process.exit(0);
