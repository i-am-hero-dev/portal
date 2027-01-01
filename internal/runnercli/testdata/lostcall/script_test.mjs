import test from "node:test";
import assert from "node:assert/strict";
import { lostCalls, answer } from "../../lost_call.mjs";

let id = 0;
// call is one call with its answer, as Claude Code stores them.
function call(name, input, result = "{}", turn = "now") {
  id++;
  const failed = result !== "{}";
  const use = { type: "tool_use", id: `toolu_${id}`, name, input };
  return [
    { type: "assistant", message: { id: `msg_of_${id}`, content: [use] } },
    { type: "api-request-blob", message: { content: [use] } },
    { type: "user", promptId: turn, message: { content: [{ type: "tool_result", tool_use_id: use.id, content: result, is_error: failed }] } },
  ];
}
const refused = (name, input = {}, turn = "now") => call(name, input, `<tool_use_error>Error: No such tool available: ${name}</tool_use_error>`, turn);
const lines = (...calls) => calls.flat().map((e) => JSON.stringify(e)).join("\n");
// beside puts calls into one answer of the model: first all calls, then their results.
let answers = 0;
function beside(...calls) {
  const message = `msg_${++answers}`;
  for (const [use, blob] of calls) use.message.id = blob.message.id = message;
  return [...calls.flatMap((c) => c.slice(0, 2)), ...calls.map((c) => c[2])];
}
const full = "mcp__iamhero__update_task";
const left = (...calls) => lostCalls(lines(...calls), "now");
const lost = (...calls) => left(...calls).lost.map(({ tool, input }) => ({ tool, input }));

test("which calls are lost", () => {
  const done = { task_key: "DEMO-1", status: "done" };
  const title = { task_key: "DEMO-1", title: "new" };
  const other = { task_key: "DEMO-2", status: "done" };
  const no = "Error: not allowed";
  const one = { tool: "update_task", input: {} };
  const first = { tool: "update_task", input: done };
  for (const [name, got, want] of [
    ["nothing refused", lost(call(full, done)), []],
    ["no input", lost(refused("update_task")), [one]],
    ["with input", lost(refused("update_task", done)), [first]],
    ["a placeholder", lost(refused("update_task_placeholder")), [one]],
    ["a longer one", lost(refused("update_task_placeholder_guard")), [one]],
    ["the full name", lost(refused(full)), [one]],
    ["the same call came again", lost(refused("update_task", done), call(full, done)), []],
    ["its fields in another order", lost(refused("update_task", done), call(full, { status: "done", task_key: "DEMO-1" })), []],
    ["it came again and the hub said no", lost(refused("update_task", done), call(full, done, no)), []],
    ["it came again under a wrong name first", lost(refused("update_task", done), refused("update_task", done), call(full, done)), []],
    ["another change of the same task", lost(refused("update_task", done), call(full, title)), [first]],
    ["another value", lost(refused("update_task", done), call(full, { ...done, status: "review" })), [first]],
    ["more than was refused", lost(refused("update_task", { task_key: "DEMO-1" }), call(full, done)), [{ tool: "update_task", input: { task_key: "DEMO-1" } }]],
    ["less than was refused", lost(refused("update_task", done), call(full, { task_key: "DEMO-1" })), [first]],
    ["another task", lost(refused("update_task", done), call(full, other)), [first]],
    ["another tool", lost(refused("update_task", done), call("mcp__iamhero__get_task", done)), [first]],
    ["no input, then a full call", lost(refused("update_task"), call(full, other)), [one]],
    ["no input, and the hub refused that too", lost(refused("update_task"), call(full, {}, "Error: task_key is required")), [one]],
    ["a tool that needs no input", lost(refused("list_projects"), call("mcp__iamhero__list_projects", {})), []],
    ["two were refused, one came", lost(refused("update_task", done), refused("update_task", other), call(full, other)), [first]],
    ["it came before", lost(call(full, done), refused("update_task", done)), [first]],
    ["beside the same one, before it", lost(beside(refused("update_task", done), call(full, done))), []],
    ["beside the same one, after it", lost(beside(call(full, done), refused("update_task", done))), []],
    ["beside another change, before it", lost(beside(refused("update_task", done), call(full, title))), [first]],
    ["beside another change, after it", lost(beside(call(full, title), refused("update_task", done))), [first]],
    ["no input, beside a full call", lost(beside(call(full, done), refused("update_task"))), [one]],
    ["it came again and Claude Code cancelled it", lost(refused("update_task", done), call(full, done, "<tool_use_error>Sibling tool call errored</tool_use_error>")), [first]],
    ["a tool of a shell", lost(refused("bash"), refused("Bash")), []],
    ["a tool of another server", lost(refused("mcp__acme__update_task"), refused("mcp__acme__guide")), []],
    ["the one name without an underscore", lost(refused("guide")), [{ tool: "guide", input: {} }]],
    ["a placeholder for it", lost(refused("guide_placeholder")), [{ tool: "guide", input: {} }]],
    ["its full name", lost(refused("mcp__iamhero__guide")), [{ tool: "guide", input: {} }]],
    ["it came again", lost(refused("guide"), refused("guide_placeholder"), call("mcp__iamhero__guide", {})), []],
    ["it came again for another topic", lost(refused("guide", { topic: "runs" }), call("mcp__iamhero__guide", {})), [{ tool: "guide", input: { topic: "runs" } }]],
    ["the prefix of another client", lost(refused("mcp__plugin_iamhero_iamhero__update_task", done)), [first]],
    ["a part of the prefix", lost(refused("iamhero__update_task", done), refused("iamhero__guide")), [first, { tool: "guide", input: {} }]],
    ["a tool of Claude Code", lost(refused("TodoWrite"), refused("WebFetch")), []],
    ["it came again and timed out", lost(refused("update_task", done), call(full, done, "MCP error -32001: Request timed out")), []],
    ["in an earlier turn", lost(refused("update_task", {}, "before")), []],
    ["the hub names the words", lost(call(full, {}, "Error: the text has No such tool available: x")), []],
  ]) {
    assert.deepEqual(got, want, name);
  }
});

test("a half written line is left out", () => {
  assert.equal(lostCalls(lines(refused("update_task")) + '\n{"type":"assi', "now").lost.length, 1);
});

test("the model is asked once, and told what to compare", () => {
  const done = { task_key: "DEMO-1", status: "done" };
  const read = () => lines(refused("update_task", done), refused("update_task"), refused("update_task"), call(full, { task_key: "DEMO-2" }), call(full, { task_key: "DEMO-3" }, "Error: not allowed"), call("mcp__iamhero__get_task", done));
  const said = JSON.parse(answer({ prompt_id: "now" }, read));
  assert.equal(said.decision, "block");
  const list = said.reason.slice(said.reason.indexOf("\n\n") + 2);
  assert.equal(
    list,
    `Calls that reached nobody:\n- ${full} ${JSON.stringify(done)}\n- ${full} without input\n` +
      `\nCalls to iamhero in this turn under the right name that can be the same steps, the newest first:\n- ${full} {"task_key":"DEMO-3"} MAY HAVE ARRIVED (answers, the newest first: Error: not allowed)\n- ${full} {"task_key":"DEMO-2"} ACCEPTED (answers, the newest first: accepted)\n`,
  );
  assert.equal(answer({ prompt_id: "now", stop_hook_active: true }, read), "");
  assert.equal(answer({ prompt_id: "now" }, () => ""), "");
});

test("long inputs and long lists fit into what a hook may say", () => {
  const body = (i) => ({ task_key: `DEMO-${i}`, body: "🙂".repeat(3000) });
  const all = Array.from({ length: 40 }, (_, i) => [refused("comment_task", body(i)), call("mcp__iamhero__comment_task", body(100 + i))]).flat();
  const said = JSON.parse(answer({ prompt_id: "now" }, () => lines(...all)));
  assert.ok(said.reason.length < 10000, String(said.reason.length));
  assert.doesNotMatch(said.reason, /\p{Surrogate}/u, "no half of a character");
  assert.match(said.reason, /Never repeat a step that is marked ACCEPTED or MAY HAVE ARRIVED, .* or one that you made with another tool/);
  assert.match(said.reason, /- and \d+ more: look at your own calls/);
  const [, more, there] = said.reason.match(/- and (\d+) more, (\d+) of them accepted or may have arrived: look at your own calls/);
  assert.equal(more, there);
  assert.ok(said.reason.includes('"DEMO-139"') && !said.reason.includes('"DEMO-100"'), "the newest of what was sent");
});

test("two inputs that differ only behind the cut are two calls", () => {
  const long = (end) => refused("comment_task", { task_key: "DEMO-1", body: "x".repeat(5000) + end });
  const said = JSON.parse(answer({ prompt_id: "now" }, () => lines(long("a"), long("b"), long("a"))));
  assert.equal(said.reason.split("(cut here)").length - 1, 2);
});

test("an odd entry does not stop the check", () => {
  const odd = JSON.stringify({ type: "user", promptId: "now", message: { content: [null, { type: "tool_result", tool_use_id: "x", content: [null] }] } });
  assert.equal(lostCalls(odd + "\n" + lines(refused("update_task")), "now").lost.length, 1);
});

test("whether a call arrived is said from all its answers", () => {
  const name = "mcp__iamhero__comment_task";
  const input = { task_key: "DEMO-1", body: "x" };
  const c = (n = "") => `<tool_use_error>Cancelled${n}</tool_use_error>`;
  const t = "MCP error -32001: Request timed out";
  const accepted = () => call(name, input);
  const cancelled = (n) => call(name, { body: "x", task_key: "DEMO-1" }, c(n));
  const timeout = () => call(name, input, t);
  const said = (...calls) => {
    const { reason } = JSON.parse(answer({ prompt_id: "now" }, () => lines(refused("comment_task"), ...calls)));
    return [...reason.matchAll(/\} ([A-Z ]+) \(answers, the newest first: (.*)\)\n/g)].map((m) => [m[1], m[2]]);
  };
  const four = [1, 2, 3, 4].map(cancelled);
  const newest = [4, 3, 2, 1].map(c).join(" | ");
  for (const [calls, want] of [
    [[cancelled(), accepted()], [["ACCEPTED", `accepted | ${c()}`]]],
    [[accepted(), cancelled()], [["ACCEPTED", `${c()} | accepted`]]],
    [[cancelled(), timeout()], [["MAY HAVE ARRIVED", `${t} | ${c()}`]]],
    [[timeout(), cancelled()], [["MAY HAVE ARRIVED", `${c()} | ${t}`]]],
    [[timeout(), accepted()], [["ACCEPTED", `accepted | ${t}`]]],
    [[cancelled()], [["NOT SENT", c()]]],
    [[timeout(), ...four], [["MAY HAVE ARRIVED", `${newest} | and 1 more`]]],
    [[cancelled(0), ...four], [["NOT SENT", `${newest} | and 1 more`]]],
    [[accepted(), ...four], [["ACCEPTED", `${newest} | and 1 more`]]],
    [[call(name, { task_key: "DEMO-2" }), accepted(), call(name, { task_key: "DEMO-2" }, "Error: no")], [["ACCEPTED", "Error: no | accepted"], ["ACCEPTED", "accepted"]]],
  ]) {
    assert.deepEqual(said(...calls), want);
  }
});

test("a cut list says how many of the calls left out may have arrived", () => {
  const name = "mcp__iamhero__comment_task";
  const body = (i) => ({ task_key: `DEMO-${i}`, body: "x".repeat(400) });
  const later = Array.from({ length: 20 }, (_, i) => call(name, body(100 + i), "<tool_use_error>Cancelled</tool_use_error>"));
  const { reason } = JSON.parse(answer({ prompt_id: "now" }, () => lines(refused("comment_task"), call(name, body(1)), call(name, body(2), "Request timed out"), ...later)));
  assert.match(reason, /more, 2 of them accepted or may have arrived/);
});

test("every form of a name means the tool", () => {
  for (const [name, want] of [
    ["updateTask", "update_task"],
    ["Update_task", "update_task"],
    ["update-task", "update_task"],
    ["iamhero_update_task", "update_task"],
    ["mcp__iamhero_update_task", "update_task"],
    ["mcp__Iamhero__update_task", "update_task"],
    ["mcp_iamhero_update_task", "update_task"],
    ["plugin_iamhero_iamhero__update_task", "update_task"],
    ["update_task_dummy", "update_task"],
    ["update_task__placeholder", "update_task"],
    ["Guide", "guide"],
    ["list_tasks_placeholder", "list_tasks"],
    ["mcp__iamhero__list_task", "list_task"],
    ["update_tasks", "update_tasks"],
  ]) {
    const input = { task_key: "DEMO-1" };
    assert.deepEqual(lost(refused(name, input)), [{ tool: want, input }], name);
    if (want === "update_task") assert.deepEqual(lost(refused(name, input), call(full, input)), [], name);
  }
});

test("beside a name that means no tool stand all calls to iamhero", () => {
  const read = () => lines(refused("message_session", { text: "x" }), call("mcp__iamhero__send_session_message", { text: "x" }), call("mcp__acme__send", {}));
  const { reason } = JSON.parse(answer({ prompt_id: "now" }, read));
  assert.ok(reason.includes('reached nobody:\n- message_session {"text":"x"}\n'), reason);
  assert.match(reason, /- mcp__iamhero__send_session_message \{"text":"x"\} ACCEPTED/);
  assert.ok(!reason.includes("acme"));
  const long = JSON.parse(answer({ prompt_id: "now" }, () => lines(refused(`a_${"x".repeat(4000)}`), refused("update_task")))).reason;
  assert.ok(long.includes(`- ${full} without input`), "a long name does not push the others out");
});
