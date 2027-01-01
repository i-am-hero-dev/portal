// One command that checks a hosted Claude session end to end in a browser, as
// a test user: a message, the loss of the keeper with Retry, and Take over in
// herdr. Nobody signs in, tags a task or picks a machine by hand.
//
//   node smoke/main.mts                          own hub, built from this checkout
//   node smoke/main.mts --hub https://iamhero.dev  the test account there
//   --ttl <minutes>  when everything is removed at the latest (default 40)
//   --headed         show the browser
//
// Exit code: 0 passed, 1 failed, 2 not started because something is missing.
import { spawn } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { parseArgs } from "node:util";
import { chromium, type Browser } from "@playwright/test";
import { cleanup, sweep } from "./cleanup.mts";
import * as flow from "./flow.mts";
import { Machine, modelEndpoint, type Endpoint } from "./machine.mts";
import { Report } from "./report.mts";
import { byGitHub, byLink, open, type GitHubUser } from "./signin.mts";
import { startStack, type Hub } from "./stack.mts";
import { State, agentBoxes, run, sleep, smokeDir, tryRun, until } from "./state.mts";

const { values: arg } = parseArgs({ options: { hub: { type: "string" }, ttl: { type: "string", default: "40" }, headed: { type: "boolean", default: false } } });
const envFile = path.join(smokeDir, "../.env");
if (existsSync(envFile)) process.loadEnvFile(envFile);

type Access = { ep: Endpoint; github?: GitHubUser };

/** Everything the check needs from outside; checked before anything starts. */
function access(): Access {
  const missing: string[] = [];
  const need = (ok: unknown, what: string) => void (ok || missing.push(what));
  need(tryRun("docker", ["info", "--format", "{{.ServerVersion}}"]).trim(), "Docker is not running");
  need(tryRun("herdr-app", ["status"]), "herdr is not open");
  need(existsSync(chromium.executablePath()), "no browser: run `npx playwright install chromium` in tests/playwright");
  let ep: Endpoint = { base: "", key: "" };
  try {
    ep = modelEndpoint();
  } catch (e) {
    missing.push((e as Error).message);
  }
  let github: GitHubUser | undefined;
  if (arg.hub) {
    const { SMOKE_GITHUB_USER: user = "", SMOKE_GITHUB_PASSWORD: password = "", SMOKE_GITHUB_TOTP: key = "" } = process.env;
    need(user && password, `the test account of ${arg.hub}: SMOKE_GITHUB_USER and SMOKE_GITHUB_PASSWORD in tests/playwright/.env`);
    need(arg.hub.startsWith("https://"), "--hub must be an https address");
    github = { user, password, totp: key };
  }
  if (missing.length) {
    console.error("Not started:\n" + missing.map((m) => `  - ${m}`).join("\n"));
    process.exit(2);
  }
  return { ep, github };
}

const about = `This is an automatic check of the session itself. There is nothing to build.
1. Run \`sleep 20\` with the Bash tool, again and again, one call at a time.
2. A message from the owner will bring a code word. Remember it, answer with one short sentence and go on with step 1.
3. If you were interrupted, go on with step 1.
4. Stop only when a message says FINISH: answer "finished" and end your turn. After 40 calls stop anyway.
Use no other tool and no other command.`;

async function check(s: State, hub: Hub, acc: Access, report: Report, browser: { b?: Browser }): Promise<void> {
  const signIn = acc.github ? byGitHub(hub, acc.github) : byLink(hub, "smoke@example.test");
  const start = async (): Promise<flow.Ctx> => {
    await browser.b?.close();
    browser.b = await chromium.launch({ headless: !arg.headed });
    const page = await browser.b.newPage({ viewport: { width: 1280, height: 1000 } });
    page.setDefaultTimeout(20_000);
    page.on("dialog", (d) => void d.accept().catch(() => undefined));
    await open(page, `${hub.url}/today`, signIn);
    report.state("sign-in", `signed in with a clean browser (${++signIns})`);
    return { page, url: hub.url, signIn, s, report };
  };
  let signIns = 0;
  let c = await start();
  const shot = (name: string) => c.page.screenshot({ path: path.join(report.dir, `${name}.png`), fullPage: true });
  let task = "";
  try {
    if (acc.github) {
      await flow.sweepAccount(c);
      await flow.revokeMachines(c);
    }
    const m = new Machine(s, acc.ep);
    report.state("machine", await flow.pairMachine(c, m));
    // The first word becomes the key of the project, so it is a random one: the
    // key of a deleted project cannot take new tasks, and only ten are made of one word.
    const project = await flow.createProject(c, `Smoke${letters(s.m.id)} until ${Math.ceil(Date.parse(s.m.expiresAt) / 1000)}`);
    await flow.saveDefaults(c, project.key);
    task = await flow.createTask(c, project.id, "Wait for messages of the browser check", about);
    const id = await flow.startRun(c, task);
    report.fact("run", id);
    await flow.sessionState(c, id, /running/i, 180);
    const talk = await flow.conversation(c);
    report.fact("conversation", talk);
    s.add("talks", talk);
    if (!agentBoxes(talk).length) throw new Error("the agent does not run in a container of its own");

    const word = `heron-${s.m.id.replace(/[^a-z0-9]/g, "")}`;
    await flow.started(c);
    await flow.send(c, `The code word is ${word}.`);
    await flow.command(c, "message", word, "executed", 120);
    await shot("1-message");

    // The browser is lost, and with it the sign-in.
    c = await start();
    flow.loseKeeper(s);
    report.state("keeper", "killed");
    await flow.openSession(c, id);
    await c.page.locator("button#session-retry-button").waitFor({ timeout: 180_000 });
    await flow.sessionState(c, id, /./, 5);
    report.state("problem", "shown");
    await shot("2-lost");
    await c.page.locator("button#session-retry-button").click();
    await flow.command(c, "retry", "Retry", "executed", 180);
    await until("the problem to be gone", 30, async () => (await c.page.locator("#session-retry-why").count()) === 0);
    report.state("problem", "gone");
    await flow.sessionState(c, id, /running/i, 60);
    await shot("3-retried");

    await flow.takeOver(c, task);
    report.state("take over", "asked, waits for the end of the turn");
    await flow.openSession(c, id);
    await flow.send(c, "FINISH");
    await flow.command(c, "finish", "FINISH", "executed", 120);
    const terminal = await flow.herdrTerminal(s, talk, 180);
    report.state("take over", "the same conversation is open in herdr");
    await flow.openSession(c, id);
    await flow.sessionState(c, id, /exited|cleaned|ended|finished|done/i, 60);
    // The keeper itself stays for ten minutes, so that the runner can read the
    // end of the session; the agent is what must be gone.
    await until("the old agent's container to be gone", 60, () => agentBoxes(talk).length === 0);
    report.state("old agent", "stopped, its container is gone");
    const checks = flow.said(s, talk, "Treat the interrupted call as unconfirmed");
    if (checks !== 1) throw new Error(`the agent got ${checks} self-check messages, not one`);
    report.fact("self-checks", "1");
    await flow.askInHerdr(s, terminal, talk, "What is the code word? Answer with the word only.", word);
    report.state("take over", "Claude in herdr knows the code word");
    await shot("4-taken-over");
    await flow.leaveAccount(c, project.id);
    report.state("account", "project and machine removed");
  } catch (e) {
    // A page of another site (the GitHub sign-in) is not kept.
    if (c.page.url().startsWith(hub.url)) await shot("failed").catch(() => undefined);
    if (task) {
      const late = sleep(60_000).then(() => Promise.reject(new Error("no answer in 60 s")));
      await Promise.race([flow.stopRun(c, task), late]).catch((why: Error) => console.error(`the run was not stopped: ${safe(why.message)}`));
    }
    throw e;
  }
}

const letters = (id: string) => [...id].map((ch) => String.fromCharCode(97 + (ch.charCodeAt(0) % 26))).join("");

const acc = access();
/** Playwright writes the text it could not type into its error, a password too. */
function safe(text: string): string {
  return [acc.ep.key, acc.github?.password, acc.github?.totp].reduce<string>((t, secret) => (secret ? t.replaceAll(secret, "***") : t), text);
}
for (const id of await sweep()) console.log(`removed what was left of check ${id}`);
const s = State.create(Number(arg.ttl));
// Removes everything when the time is over, whatever happens to this process.
spawn(process.execPath, [path.join(smokeDir, "cleanup.mts"), "--watch", s.dir], { detached: true, stdio: "ignore" }).unref();
const report = new Report(path.join(smokeDir, "../test-results/smoke", s.m.id));
report.fact("check", `${s.m.id}, removed at the latest ${s.m.expiresAt}`);
const browser: { b?: Browser } = {};
let error: unknown;
const stopped = new Promise<never>((_, reject) => {
  for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"] as const) process.once(sig, () => reject(new Error(`stopped by ${sig}`)));
});
// A forgotten wait of the browser must not skip the clean-up either.
process.on("unhandledRejection", (e) => {
  error ??= e;
});
stopped.catch(() => undefined);
try {
  const work = async () => {
    const hub = arg.hub ? { url: arg.hub.replace(/\/+$/, ""), log: "" } : await startStack(s);
    report.fact("hub", `${hub.url} ${run("git", ["-C", smokeDir, "rev-parse", "--short", "HEAD"]).trim()}`);
    await check(s, hub, acc, report, browser);
  };
  await Promise.race([work(), stopped]);
} catch (e) {
  error = e;
}
await browser.b?.close().catch(() => undefined);
const token = existsSync(s.path("runner.token")) ? readFileSync(s.path("runner.token"), "utf8").trim() : "";
const left = await cleanup(s);
if (left.length) console.error(`not removed yet: ${left.join(", ")}\nThe guard tries again when the time is over, and so does a later check.`);
const result = error ? `failed: ${safe((error as Error).message)}` : "passed";
report.save(result);
const leaked = report.dropSecrets([acc.ep.key, token, acc.github?.password ?? "", acc.github?.totp ?? ""]);
if (leaked.length) console.error(`deleted, held a secret: ${leaked.join(", ")}`);
console.log(`\n${result}\nreport: ${report.dir}`);
process.exit(error || leaked.length || left.length ? 1 : 0);
