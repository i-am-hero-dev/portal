// The Stop hook of an orchestrator run: Claude Code runs it before a turn ends. The model
// sometimes calls a tool under a name that does not exist ("get_task" and
// "get_task_placeholder" for "mcp__iamhero__get_task"), often without input. Claude Code
// refuses such a call, so it reached nobody. When the same call did not come again in this
// turn, the model is asked for it, once: only the model knows what it wanted. Nothing is
// sent for it.
import { readFileSync } from "node:fs";

const hub = "mcp__iamhero__";
const noSuchTool = /^(?:<tool_use_error>)?Error: No such tool available: ([A-Za-z0-9_-]{1,128})/;

// tools are those of an orchestrator run (TestOrchestratorTools_TheHookKnowsThem).
const tools = [
  "approve_commit", "ask_owner", "assign_task", "clear_mark", "comment_task", "create_task",
  "end_review", "get_project", "get_task", "guide", "hold_commit", "list_open_prs",
  "list_sessions", "list_tasks", "list_verdicts", "release_candidate", "release_status",
  "review_history", "search_tasks", "send_session_message", "start_review", "start_run",
  "unassign_task", "update_task", "wal_append", "wal_read", "work_in_flight",
];

// meant is the tool behind a name in any form: "updateTask", "update_task_placeholder" and
// "mcp__plugin_iamhero_iamhero__update_task" all mean update_task. A name that begins with
// none of the tools comes back without our prefix.
function meant(name) {
  const plain = name
    .replace(/([a-z0-9])([A-Z])/g, "$1_$2")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^(?:(?:mcp|plugin|iamhero)_)+/, "");
  const found = tools.filter((t) => `${plain}_`.startsWith(`${t}_`));
  return found.sort((a, b) => b.length - a.length)[0] ?? plain;
}

// ofHub tells a refused call of ours from one of another server or of a shell, whose names
// have no underscore.
function ofHub(name) {
  if (/^mcp__/i.test(name)) return /^mcp__(?:plugin_)?iamhero_/i.test(name);
  return name.includes("_") || tools.includes(meant(name));
}

// same compares two inputs, whatever the order of their fields.
const sorted = (_, v) => (v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v);
const same = (a, b) => JSON.stringify(a, sorted) === JSON.stringify(b, sorted);
const isEmpty = (input) => Object.keys(input).length === 0;

// madeBy tells whether the call that reached the hub is the refused one. Only the same
// input shows that: another change of the same task is another step. An empty input shows
// nothing, unless the hub took it: then the tool needs none. What Claude Code itself
// refused or cancelled may never have arrived.
const madeBy = (refused, sent) => !sent.local && refused.tool === sent.tool && same(refused.input, sent.input) && !(isEmpty(sent.input) && sent.failed);

const text = (content) => (Array.isArray(content) ? content.map((c) => c?.text ?? "").join("") : String(content ?? ""));

// lostCalls lists the refused calls of a turn that did not come again, and the calls of
// the same tools that reached the hub: all of them when a refused name means no tool.
export function lostCalls(transcript, turn) {
  const calls = new Map(); // by id: a call is stored more than once
  let lost = [];
  const sent = [];
  for (const line of transcript.split("\n")) {
    let entry;
    try {
      entry = JSON.parse(line);
    } catch {
      continue; // the last line can be half written
    }
    const content = entry?.message?.content;
    if (!Array.isArray(content)) continue;
    for (const part of content) {
      if (part?.type === "tool_use" && entry.type === "assistant") calls.set(part.id, { ...part, message: entry.message.id });
      if (part?.type !== "tool_result" || entry.type !== "user" || entry.promptId !== turn) continue;
      const use = calls.get(part.tool_use_id);
      if (!use) continue;
      calls.delete(part.tool_use_id);
      const call = { tool: meant(use.name), input: use.input ?? {}, message: use.message, failed: Boolean(part.is_error) };
      const said = call.failed ? text(part.content) : "";
      if (noSuchTool.test(said)) {
        // The right call can stand beside it in one answer, with its result first.
        if (ofHub(use.name) && !sent.some((s) => s.message === call.message && madeBy(call, s))) lost.push(call);
      } else if (use.name.startsWith(hub)) {
        // It reached the hub, whatever the hub said.
        call.local = said.startsWith("<tool_use_error>");
        call.error = said;
        lost = lost.filter((l) => !madeBy(l, call));
        sent.push(call);
      }
    }
  }
  return { lost, sent: sent.filter((s) => lost.some((l) => l.tool === s.tool || !tools.includes(l.tool))) };
}

// Claude Code cuts what a hook says at 10,000 characters. The model has the whole input in
// its context, so a part of it is enough to find it there.
const mostShown = 300;
const mostListed = 3500;
const cut = (s, most) => (s.length > most ? s.slice(0, most).replace(/[\uD800-\uDBFF]$/, "") + "… (cut here)" : s); // no half of a character

const mostAnswers = 4;

// arrived says whether calls with one input reached iamhero. It looks at every answer, so
// that nothing that is cut later can hide a call that arrived.
function arrived(calls) {
  if (calls.some((c) => !c.failed)) return "ACCEPTED";
  return calls.every((c) => c.local) ? "NOT SENT" : "MAY HAVE ARRIVED";
}

// answersOf explains that: the different answers, the newest first.
function answersOf(calls) {
  const all = [...new Set(calls.map((c) => (c.failed ? c.error || "an error without text" : "accepted")).reverse())];
  const more = all.length - mostAnswers;
  const shown = all.slice(0, mostAnswers).map((a) => cut(a, 100));
  return ` ${arrived(calls)} (answers, the newest first: ${shown.join(" | ")}${more > 0 ? ` | and ${more} more` : ""})`;
}

// sameInput puts the calls of a tool with the same whole input together: a cut one can
// look like another.
function sameInput(calls) {
  const byInput = new Map();
  for (const c of calls) {
    const key = c.tool + JSON.stringify(c.input, sorted);
    byInput.set(key, [...(byInput.get(key) ?? []), c]);
  }
  return [...byInput.values()];
}

// named lists the calls, a line for each different one, as many as fit. left says what to
// know about those that do not.
function named(calls, line, left) {
  let list = "";
  let n = 0;
  for (; n < calls.length; n++) {
    const { tool, input } = calls[n][0];
    const next = `- ${tools.includes(tool) ? hub : ""}${cut(tool, 128)} ${isEmpty(input) ? "without input" : cut(JSON.stringify(input), mostShown)}${line(calls[n])}\n`;
    if (list.length + next.length > mostListed) break;
    list += next;
  }
  return list + (n < calls.length ? `- and ${calls.length - n} more${left(calls.slice(n))}: look at your own calls of this turn\n` : "");
}

function reachedList(sent) {
  if (sent.length === 0) return "";
  const calls = sameInput(sent).sort((a, b) => sent.indexOf(b.at(-1)) - sent.indexOf(a.at(-1)));
  const left = (rest) => `, ${rest.filter((c) => arrived(c) !== "NOT SENT").length} of them accepted or may have arrived`;
  return `\nCalls to iamhero in this turn under the right name that can be the same steps, the newest first:\n${named(calls, answersOf, left)}`;
}

export function answer(input, read) {
  if (input.stop_hook_active) return ""; // asked already, the turn may end
  const { lost, sent } = lostCalls(read(input.transcript_path), input.prompt_id);
  if (lost.length === 0) return "";
  return JSON.stringify({
    decision: "block",
    reason:
      "Some of your calls in this turn had a wrong name and reached nobody. They are listed below. " +
      "For each of them, recall what it was meant to do and compare that with the calls that you made under the right name. " +
      "Make only the steps that are missing, that are still needed and that are in your list of tools, with their full input. " +
      "Never repeat a step that is marked ACCEPTED or MAY HAVE ARRIVED, also when its answer was an error or did not come, or one that you made with another tool. " +
      "Then end your turn again, with your state between <state> and </state>.\n" +
      `\nCalls that reached nobody:\n${named(sameInput(lost), () => "", () => "")}${reachedList(sent)}`,
  });
}

if (process.argv[2] === "stop") {
  try {
    process.stdout.write(answer(JSON.parse(readFileSync(0, "utf8")), (path) => readFileSync(path, "utf8")));
  } catch (err) {
    console.error(`the calls of the turn were not checked: ${err.message}`); // the turn ends as without the hook
  }
}
