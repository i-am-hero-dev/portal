// One turn of the real Claude Code with a model that follows a script and a hub that
// records its calls. Arguments: the settings file, the script. Prints what happened.
import http from "node:http";
import { spawn } from "node:child_process";
import { writeFileSync } from "node:fs";

const [settings, script] = [process.argv[2], JSON.parse(process.argv[3])];
const hub = []; // the calls that reached it
const asked = []; // what the hook told the model
let answers = 0;

const body = async (req) => {
  let b = "";
  for await (const part of req) b += part;
  return b ? JSON.parse(b) : {};
};
const listen = (handler) =>
  new Promise((ready) => {
    const s = http.createServer(handler).listen(0, "127.0.0.1", () => ready(`http://127.0.0.1:${s.address().port}`));
  });

const model = await listen(async (req, res) => {
  const { messages, tools } = await body(req);
  if (!req.url.startsWith("/v1/messages") || !tools?.length) {
    res.setHeader("content-type", "application/json");
    return res.end('{"input_tokens":1}');
  }
  const last = JSON.stringify(messages.at(-1).content);
  if (last.includes("reached nobody")) asked.push(last);
  const step = script[answers++] ?? { text: "nothing is left <state>end</state>" };
  res.setHeader("content-type", "text/event-stream");
  const send = (type, data) => res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...data })}\n\n`);
  send("message_start", { message: { id: `msg_${answers}`, type: "message", role: "assistant", model: "claude-sonnet-5-5", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 1, output_tokens: 1 } } });
  const calls = step.tool ? [step, ...(step.beside ?? [])] : [];
  calls.forEach((c, index) => {
    send("content_block_start", { index, content_block: { type: "tool_use", id: `toolu_${answers}_${index}`, name: c.tool, input: {} } });
    send("content_block_delta", { index, delta: { type: "input_json_delta", partial_json: JSON.stringify(c.input) } });
    if (index < calls.length - 1) send("content_block_stop", { index });
  });
  if (!step.tool) {
    send("content_block_start", { index: 0, content_block: { type: "text", text: "" } });
    send("content_block_delta", { index: 0, delta: { type: "text_delta", text: step.text } });
  }
  send("content_block_stop", { index: Math.max(calls.length - 1, 0) });
  send("message_delta", { delta: { stop_reason: step.tool ? "tool_use" : "end_turn", stop_sequence: null }, usage: { output_tokens: 1 } });
  send("message_stop", {});
  res.end();
});

const tool = (name) => ({ name, description: name, inputSchema: { type: "object", properties: { task_key: { type: "string" }, title: { type: "string" }, status: { type: "string" } } } });
const mcp = await listen(async (req, res) => {
  const { id, method, params } = await body(req);
  if (req.method !== "POST" || id === undefined) return res.writeHead(req.method === "POST" ? 202 : 405).end();
  let result = {};
  if (method === "initialize") result = { protocolVersion: params.protocolVersion, capabilities: { tools: {} }, serverInfo: { name: "iamhero", version: "1" } };
  if (method === "tools/list") result = { tools: [tool("update_task"), tool("get_task"), tool("guide")] };
  if (method === "tools/call") {
    hub.push({ tool: params.name, input: params.arguments });
    const no = params.arguments?.status === "refuse me";
    result = { isError: no, content: [{ type: "text", text: no ? "not allowed" : "{}" }] };
  }
  res.setHeader("content-type", "application/json");
  res.end(JSON.stringify({ jsonrpc: "2.0", id, result }));
});

writeFileSync("/tmp/mcp.json", JSON.stringify({ mcpServers: { iamhero: { type: "http", url: `${mcp}/mcp` } } }));
const args = ["-p", "--input-format", "stream-json", "--verbose", "--model", "claude-sonnet-5-5", "--system-prompt", "x", "--tools", "", "--allowedTools", "mcp__iamhero", "--mcp-config", "/tmp/mcp.json", "--strict-mcp-config", "--setting-sources", "", "--settings", settings, "--output-format", "stream-json"];
const claude = spawn("claude", args, { cwd: "/tmp", stdio: ["pipe", "pipe", "inherit"], env: { ...process.env, ANTHROPIC_BASE_URL: model, ANTHROPIC_API_KEY: "invented", CLAUDE_CONFIG_DIR: "/tmp/claude", ENABLE_TOOL_SEARCH: "false" } });
let said = "";
let result;
claude.stdout.on("data", (d) => {
  said += d;
  const lines = said.split("\n");
  said = lines.pop();
  for (const line of lines) {
    const event = JSON.parse(line);
    if (event.type !== "result") continue;
    result = event.result;
    claude.stdin.end(); // the turn is over
  }
});
claude.stdin.write(JSON.stringify({ type: "user", message: { role: "user", content: "go" } }) + "\n");
claude.on("close", (code) => {
  console.log(JSON.stringify({ code, hub, asked: asked.length, answers, result }));
  process.exit(0);
});
