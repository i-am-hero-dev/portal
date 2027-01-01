// What the check does as the test user, page by page.
import { existsSync, readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import type { Page } from "@playwright/test";
import type { Machine } from "./machine.mts";
import type { Report } from "./report.mts";
import { open, type SignIn } from "./signin.mts";
import { State, herdrTerminals, keepers, run, until } from "./state.mts";

const pipeline = "claude-session@v1";

export type Ctx = { page: Page; url: string; signIn: SignIn; s: State; report: Report };

const go = (c: Ctx, at: string) => open(c.page, c.url + at, c.signIn);

/** Pairs the machine unless it is paired already, and waits until it can work. */
export async function pairMachine(c: Ctx, m: Machine): Promise<string> {
  await m.pair(c.url, async (code) => {
    await go(c, "/settings/runners");
    await c.page.locator("#runner-code").fill(code);
    await c.page.getByRole("button", { name: "Check" }).click();
    await c.page.locator("#pending-h").waitFor();
    if (!(await c.page.locator("#runners-panel").innerText()).includes(code)) throw new Error("the page shows another pairing code");
    await posts(c, /\/decide$/, () => c.page.getByRole("button", { name: "Approve" }).click());
    await c.page.locator("#pending-h").waitFor({ state: "detached" });
  });
  m.serve();
  return until("the paired machine to be online with herdr", 60, async () => {
    await go(c, "/settings/runners");
    const text = await c.page.locator("#runners-panel").innerText();
    return /ONLINE/i.test(text) && /hc \d/.test(text) && (await c.page.locator("#df-pipeline").innerText()).includes(pipeline) && "online";
  });
}

export async function createProject(c: Ctx, name: string): Promise<{ id: string; key: string }> {
  await go(c, "/projects/new");
  await c.page.locator("main #name").fill(name);
  await c.page.getByRole("button", { name: "Create project" }).click();
  await c.page.waitForURL(/\/projects\/[0-9a-f]{24}/);
  const id = /\/projects\/([0-9a-f]{24})/.exec(c.page.url())![1]!;
  return { id, key: (await c.page.locator("main .t-crumb-key").innerText()).trim() };
}

/** The project's runs use the hosted session and may wait with sleep, no more. */
export async function saveDefaults(c: Ctx, key: string): Promise<void> {
  // Choosing the project redraws the form, and a form filled in too early is
  // saved half empty. So the saved row must hold everything, in the words of
  // pipelineLabel and approvalRulesLabel (internal/runner/views/defaults.go).
  const name = c.page.locator("#run-defaults b").getByText(key, { exact: true });
  const saved = async () => {
    const row = (await name.count()) ? await name.locator("xpath=..").innerText() : "";
    return row.includes(`pipeline ${pipeline}`) && row.includes("2 approval rules");
  };
  let last: unknown;
  for (let i = 0; i < 3; i++) {
    await fillDefaults(c, key).catch((e: unknown) => (last = e));
    await go(c, "/settings/runners");
    await c.page.locator("#run-defaults form").waitFor();
    if (await saved()) return;
  }
  throw last ?? new Error("the run defaults were not saved");
}

async function fillDefaults(c: Ctx, key: string): Promise<void> {
  await go(c, "/settings/runners");
  const form = c.page.locator("#run-defaults form");
  const name = form.locator("#df-project");
  if ((await name.inputValue()) !== key) {
    // Another project's saved values come with a new form.
    await form.evaluate((el) => el.setAttribute("data-old", ""));
    await name.selectOption(key);
    await c.page.locator("#run-defaults form:not([data-old])").waitFor();
    if ((await name.inputValue()) !== key) throw new Error("the form is another project's");
  }
  await form.locator("#df-pipeline").selectOption(pipeline);
  await form.locator("#df-approvals").fill("allow Bash(sleep *)\nallow Bash(echo *)");
  await form.getByRole("button", { name: "Save defaults" }).click();
  await c.page.locator("#runners-panel").getByText("Run defaults saved.").waitFor({ timeout: 8000 });
}

/**
 * Does something that sends a form, and does it again only when the page sent
 * nothing: live rows are redrawn, and a click on a row that is just being
 * replaced is lost.
 */
async function posts(c: Ctx, to: RegExp, act: () => Promise<void>): Promise<void> {
  for (let i = 0; i < 4; i++) {
    const sent = c.page.waitForRequest((r) => r.method() === "POST" && to.test(new URL(r.url()).pathname), { timeout: 3000 }).catch(() => null);
    await act();
    const request = await sent;
    if (!request) continue;
    const answer = await request.response();
    if (!answer) throw new Error(`no answer from ${to.source}`);
    if (!answer.ok()) throw new Error(`the hub refused ${to.source}: ${answer.status()} ${answer.headers()["x-error"] ?? ""}`);
    return;
  }
  throw new Error(`the page sent nothing to ${to.source}`);
}

export async function createTask(c: Ctx, project: string, title: string, about: string): Promise<string> {
  await go(c, `/tasks/new?projectID=${project}`);
  await c.page.locator("main #title").fill(title);
  await c.page.locator("main #description").fill(about);
  await c.page.getByRole("button", { name: "Create task" }).click();
  await c.page.waitForURL((u) => /^\/(t|tasks)\/(?!new)/.test(u.pathname));
  const at = new URL(c.page.url()).pathname;
  await posts(c, /\/tags$/, async () => {
    await c.page.locator("#task-tag-input").fill("agent");
    await c.page.getByRole("button", { name: "Add tag" }).click();
  });
  await c.page.getByRole("button", { name: "Remove tag agent" }).waitFor();
  await c.page.locator("#task-runs-auto").waitFor();
  return at;
}

/**
 * What the runner last said about taking no work (short of memory or disk). It
 * says so once and not when it is over, so this is a hint. "1 of 1 runs going"
 * is no refusal: the machine has taken a run.
 */
export function notTakingWork(log: string): string {
  const why = [...log.matchAll(/"msg":"not taking work","why":"([^"]+)"/g)].at(-1)?.[1] ?? "";
  if (/runs going$/.test(why)) return "it has taken a run, but the page shows no session";
  return why && `it said it takes no work: ${why}`;
}

export async function startRun(c: Ctx, task: string): Promise<string> {
  await go(c, task);
  await posts(c, /\/runs\/auto$/, () => c.page.locator("#task-runs-auto").click());
  const link = c.page.locator('#task-runs a[href^="/runner-sessions/"]').first();
  const href = await until("the session link", 90, () => link.getAttribute("href", { timeout: 1000 }).catch(() => null)).catch((e: Error) => {
    const log = c.s.path("runner.log");
    const why = existsSync(log) ? notTakingWork(readFileSync(log, "utf8")) : "";
    throw why ? new Error(`${e.message}; about the runner: ${why}`) : e;
  });
  const id = /\/runner-sessions\/([0-9a-f]{24})/.exec(href)![1]!;
  c.s.add("runs", id);
  return id;
}

/**
 * Stops the task's run after a failed check. One left in the queue would be
 * taken first by the machine of the next check, whose own run then waits.
 */
export async function stopRun(c: Ctx, task: string): Promise<void> {
  await go(c, task);
  await c.page.locator("#task-runs-runner, #task-runs-auto, #task-runs-stop").first().waitFor();
  const stop = c.page.locator("#task-runs-stop");
  if (await stop.count()) await posts(c, /\/stop$/, () => stop.click());
}

export const openSession = (c: Ctx, runID: string) => go(c, `/runner-sessions/${runID}`);

/** Take over after this turn, from the task page. */
export async function takeOver(c: Ctx, task: string): Promise<void> {
  await go(c, task);
  await posts(c, /\/takeover$/, () => c.page.locator("#task-runs-takeover").click());
  await c.page.locator("#task-runs").getByText("when this turn ends").waitFor();
}

/** Waits for a state of the session and writes down each one on the way. */
export async function sessionState(c: Ctx, runID: string, what: RegExp, seconds: number): Promise<void> {
  if (!c.page.url().includes(runID)) await openSession(c, runID);
  await until(`session ${what.source}`, seconds, async () => {
    const text = await c.page.locator("#runner-session-state").innerText({ timeout: 1000 }).catch(() => "");
    if (text) c.report.state("session", text.replace(/\s+/g, " ").trim().toLowerCase());
    return what.test(text);
  });
}

/** Follows one line of the Sent list through its states. */
export async function command(c: Ctx, name: string, match: string, end: string, seconds: number): Promise<void> {
  const line = c.page.locator("#session-sent li").filter({ hasText: match }).first();
  await until(`${name} ${end}`, seconds, async () => {
    const got = (await line.locator(".t-chip").first().innerText({ timeout: 500 }).catch(() => "")).toLowerCase();
    if (got) c.report.state(name, got);
    if (["failed", "uncertain", "not sent"].includes(got)) throw new Error(`${name} is ${got}`);
    return got === end;
  }, 100);
  stepsOf(c, name, match);
}

type Stored = { state: string; queuedAt?: string; deliveredAt?: string; finishedAt?: string };

/** The command must have been queued, delivered and executed, in this order. */
function stepsOf(c: Ctx, name: string, match: string): void {
  const steps = ["queued", "delivered", "executed"];
  const shown = c.report.path(name).filter((x) => steps.includes(x));
  const missed = steps.filter((x) => !shown.includes(x));
  if (missed.length) c.report.fact("not seen", `${name}: ${missed.join(", ")} was too short to be seen on the page`);
  if (!c.s.m.project) {
    // Somebody else's hub: what the page showed is all there is.
    if (shown.join() !== steps.join()) throw new Error(`${name} went ${shown.join(", ")} on the page, not ${steps.join(", ")}`);
    return;
  }
  const query = `print(JSON.stringify(db.agent_runs.findOne({_id: ObjectId(${JSON.stringify(c.s.m.runs.at(-1))})}).sessionCommands.items))`;
  const all = JSON.parse(run("docker", ["compose", "-p", c.s.m.project, "exec", "-T", "mongo", "mongosh", "--quiet", "smoke", "--eval", query])) as (Stored & { kind: string; text?: string })[];
  const got = all.filter((x) => x.text?.includes(match) || x.kind === match.toLowerCase());
  if (got.length !== 1) throw new Error(`the hub stored ${got.length} commands for ${name}, not one`);
  c.report.fact("stored", `${name} ${inOrder(got[0]!)}`);
}

/** The times of an executed command; an error when a step is missing. */
export function inOrder(x: Stored): string {
  const at = [x.queuedAt, x.deliveredAt, x.finishedAt].map((t) => Date.parse(t ?? ""));
  if (x.state !== "executed" || at.some(Number.isNaN) || at[0]! > at[1]! || at[1]! > at[2]!) {
    throw new Error(`the hub stored no full path: ${x.state}, queued ${x.queuedAt}, delivered ${x.deliveredAt}, executed ${x.finishedAt}`);
  }
  return `queued ${x.queuedAt}, delivered ${x.deliveredAt}, executed ${x.finishedAt}`;
}

/** The hub takes messages only once the agent has got its task. */
export async function started(c: Ctx): Promise<void> {
  await c.page.locator("main").getByText("accepted", { exact: true }).first().waitFor({ timeout: 60_000 });
}

export async function send(c: Ctx, text: string): Promise<void> {
  await c.page.locator("#session-message-text").fill(text);
  await c.page.locator("#session-send-button").click();
}

/** Kills the keeper the hard way, as a crash would. */
export function loseKeeper(s: State): void {
  const pids = keepers(s.dir);
  if (pids.length !== 1) throw new Error(`expected one keeper of this check, found ${pids.length}`);
  process.kill(pids[0]!, "SIGKILL");
}

/** Id of the Claude conversation, as the session page shows it. */
export async function conversation(c: Ctx): Promise<string> {
  const at = c.page.locator("#session-heading").locator("xpath=ancestor::section").locator("code").first();
  return until("the conversation id on the page", 20, async () => {
    const id = await at.innerText({ timeout: 1000 }).catch(() => "");
    return /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(id) && id;
  });
}

/** The conversation as Claude keeps it, in the login of this check. */
function conversationLines(s: State, id: string): string[] {
  const root = s.path("claude", "projects");
  const file = readdirSync(root, { recursive: true }).map(String).find((f) => path.basename(f) === `${id}.jsonl`);
  if (!file) throw new Error("the conversation is not in the test login");
  return readFileSync(path.join(root, file), "utf8").split("\n");
}

/** How many messages to the agent in this conversation contain text. */
export const said = (s: State, id: string, text: string) => countSaid(conversationLines(s, id), text);

/** Claude keeps a message that came during its turn as an attachment. */
export function countSaid(lines: string[], text: string): number {
  return lines.filter((l) => {
    if (!l.includes(text)) return false;
    const x = JSON.parse(l) as { type?: string; attachment?: { type?: string } };
    return x.type === "user" || (x.type === "attachment" && x.attachment?.type === "queued_command");
  }).length;
}

/** The herdr terminal that continues the conversation of this check. */
export async function herdrTerminal(s: State, id: string, seconds: number): Promise<string> {
  return until("the conversation in herdr", seconds, () => {
    for (const t of herdrTerminals(s.dir)) {
      s.add("spaces", t.space);
      if (t.argv.join(" ").includes(`--resume ${id}`)) return t.address;
    }
    return "";
  });
}

type HerdrStatus = { state?: string; msg?: string };

/**
 * The next key for "Trust this folder?", from what the screen shows as chosen.
 * One key at a time: a key pressed while the question is being drawn is lost,
 * and Enter on "No, exit" ends Claude.
 */
export function trustKey(screen: string): "down" | "enter" | "" {
  const chosen = screen.split("\n").filter((l) => /^[\s│]*❯\s*(\d\.\s*)?(yes|no)\b/i.test(l)).at(-1);
  if (!chosen) return "";
  return /yes/i.test(chosen) ? "enter" : "down";
}

/** Asks the taken-over Claude in its terminal and waits for the answer. */
export async function askInHerdr(s: State, terminal: string, id: string, question: string, answer: string): Promise<void> {
  let last: HerdrStatus = {};
  await until("Claude in herdr to be ready", 60, () => {
    last = (JSON.parse(run("hc", ["get", terminal, "--json"])) as { status?: HerdrStatus }).status ?? {};
    // Claude asks this in every new folder; the person answers it there. This
    // is the check's own folder.
    if (last.state === "blocked" && /trust this folder/i.test(last.msg ?? "")) {
      const key = trustKey(run("hc", ["read", terminal]));
      if (key) run("hc", ["keys", terminal, key]);
    }
    return ["idle", "done"].includes(last.state ?? "");
  }).catch((e: Error) => {
    throw new Error(`${e.message}; it is ${last.state ?? "gone"}${last.msg ? ` (${last.msg})` : ""}`);
  });
  run("hc", ["send", terminal, question]);
  await until("the answer in herdr", 90, () => {
    const lines = conversationLines(s, id);
    const asked = lines.findIndex((l) => l.includes(question));
    return asked >= 0 && lines.slice(asked + 1).some((l) => l.includes('"type":"assistant"') && l.includes(answer));
  });
}

/** Leaves nothing of the check in the account: its project and its machine. */
export async function leaveAccount(c: Ctx, project: string): Promise<void> {
  await go(c, `/projects/${project}`);
  await c.page.locator(`[hx-delete="/projects/${project}"]`).first().click();
  await c.page.waitForURL((u) => !u.pathname.includes(project));
  await revokeMachines(c);
}

/** The account belongs to this check alone, so each of its machines does too. */
export async function revokeMachines(c: Ctx): Promise<void> {
  await go(c, "/settings/runners");
  const revoke = c.page.locator('#runners-panel button[hx-post$="/revoke"]');
  for (let left = await revoke.count(); left > 0; left = await revoke.count()) {
    await revoke.first().click();
    await until("the machine to be revoked", 15, async () => (await revoke.count()) < left);
  }
}

/** Removes projects of earlier checks of this account whose time is over. */
export async function sweepAccount(c: Ctx): Promise<void> {
  await go(c, "/projects");
  const links = await c.page.locator('main a[href^="/projects/"]').evaluateAll((as) => as.map((a) => ({ href: a.getAttribute("href") ?? "", text: a.textContent ?? "" })));
  for (const l of links) {
    const until = /Smoke *[a-z]+ until (\d+)/.exec(l.text)?.[1];
    const id = /^\/projects\/([0-9a-f]{24})$/.exec(l.href)?.[1];
    if (id && until && Number(until) * 1000 < Date.now()) await leaveAccount(c, id);
  }
}
