// covers: internal/runner/views/session* internal/runner/views/run_steps.go
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import { createProjectAPI, createTaskAPI, inTheme, pairRunnerAPI, revokeMachineAPI, uniqueName } from "./helpers";

// The agent of a hosted session dies while its request waits for a person. The
// machine is played by the test over the runner's own protocol, no agent works.
// That a runner update keeps such a session is TestSelfUpdate_KeepsASession-
// WaitingForAnApproval. A new user, so nothing is shared with other tests.
test.use({ storageState: { cookies: [], origins: [] } });

const PIPELINE = "claude-session@v1";
const SESSION = "12345678-1234-4000-8000-123456789abc";
const lower = (prefix: string): string => uniqueName(prefix).toLowerCase();

// inView: the whole element is on the screen, without scrolling.
async function inView(page: Page, selector: string): Promise<boolean> {
  const box = await page.locator(selector).boundingBox();
  return !!box && box.y >= 0 && box.y + box.height <= page.viewportSize()!.height;
}

// dead: the agent process ended. Otherwise only the connection to it broke, and
// after Retry the same request is back.
const losses = [
  { name: "lost", dead: true, title: "a request of an agent that died offers Retry, not a wait", issue: "keeper_blocked", header: "· agent stopped" },
  { name: "unreached", dead: false, title: "a request of an agent out of reach is not called over", issue: "keeper_lost", header: "· connection lost" },
];

for (const loss of losses) for (const [device, viewport] of Object.entries({ desktop: { width: 1400, height: 900 }, phone: { width: 390, height: 844 } })) {
  test(`${loss.title} (${device})`, async ({ page }, info) => {
    test.setTimeout(120000);
    await page.setViewportSize(viewport);
    const request = page.request;
    expect((await request.post("/auth/dev-login", { data: { email: `${lower("lost")}@example.com` } })).ok()).toBe(true);
    const project = await createProjectAPI(request, uniqueName("Lost"));
    const task = await createTaskAPI(request, project, "Release the parser", { description: "Build and release it." });
    const machine = await pairRunnerAPI(request, lower("studio"), undefined, { pipelines: ["auto@v1", PIPELINE], maxRuns: 1 });
    // The answers are not printed: a leased run carries a token.
    const send = async (path: string, epoch: number, data: object = {}) => {
      const r = await request.post(`/api/runner/v1/${path}`, { headers: { Authorization: `Bearer ${machine.token}`, "X-Run-Lease-Epoch": String(epoch) }, data, timeout: 45000 });
      expect(r.status(), path).toBe(200);
      return r.json();
    };
    try {
      await page.goto(`/tasks/${task.id}`);
      for (const tag of ["agent", `pipeline:${PIPELINE}`]) {
        await page.locator("#task-tag-input").fill(tag);
        await page.getByRole("button", { name: "Add tag", exact: true }).click();
        await expect(page.locator("#task-tags").getByRole("link", { name: tag, exact: true })).toBeVisible();
      }
      page.once("dialog", (dialog) => dialog.accept());
      await page.getByRole("button", { name: "Run agent", exact: true }).click();
      await expect(page.locator("#task-runs-stop")).toBeVisible();

      const run = await send("lease", 0);
      let seq = 0;
      const tell = (path: string, data: object) => send(`runs/${run.id}/${path}`, run.leaseEpoch, data);
      const event = (e: object) => tell("events", { lastSeq: ++seq, events: [{ ...e, seq, time: new Date().toISOString() }] });
      const command = (data: object) => tell("commands", { session: SESSION, ...data });
      const ask = async (id: string, handle: string) => {
        await event({ kind: "approval", approval: { id, tool: "Bash", input: { command: "make release" } } });
        await tell("approval", { op: "sync", session: SESSION, pending: [{ handle, request: id, tool: "Bash" }] });
      };

      await tell("report", { state: "running", sessionID: SESSION, keeperSession: true });
      await command({ op: "open", keeper: "keeper-one" });
      await command({ op: "next" });
      for (const state of ["delivered", "executed"]) await command({ op: "receipt", id: run.id, keeper: "keeper-one", state });
      await ask("req-1", "a".repeat(64));

      await page.goto(`/runner-sessions/${run.id}`);
      const approvals = page.locator("#runner-session-approvals");
      await expect(approvals).toContainText("1 waiting for you");
      await expect(approvals.getByRole("button", { name: "Allow once" })).toBeVisible();

      // The agent is lost. The open page says so by itself.
      if (loss.dead) await event({ kind: "exited", err: "agent exited with code 137" });
      await command({ op: "close" });
      await tell("report", { state: "preparing", sessionID: SESSION, keeperSession: true, keeperIssue: loss.issue });
      await expect(approvals).toContainText(loss.header);
      if (!loss.dead) {
        await expect(approvals).toContainText("you can answer it here after a Retry");
        await expect(page.locator("#runner-session")).not.toContainText(/agent stopped|agent process stopped|request is over/);
      }
      await expect(page.locator("#runner-session-state")).toContainText("needs you: Retry");
      await expect(approvals).not.toContainText(/waiting for you\b/);
      await expect(approvals.getByRole("button", { name: "Allow once" })).toHaveCount(0);
      const retry = approvals.getByRole("button", { name: "Retry", exact: true });
      await expect(retry).toBeVisible();
      expect(await inView(page, "#approvals-retry-button"), "Retry is on the first screen").toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), "no sideways scroll").toBe(true);
      for (const theme of ["dark", "light"] as const) {
        await info.attach(`${loss.name}-${device}-${theme}`, { body: await inTheme(page, theme, () => page.screenshot({ fullPage: true })), contentType: "image/png" });
      }

      await page.waitForTimeout(700); // taps right after a redraw are ignored
      await retry.click();
      await expect(approvals).toContainText("Retry is on its way");
      await expect(page.locator("#session-retry")).toContainText("Retry is on its way");
      await expect(page.locator("#approvals-retry-button")).toBeFocused();
      await expect(page.locator("#session-send")).not.toContainText("Press Retry");
      await info.attach(`retrying-${loss.name}-${device}`, { body: await page.screenshot({ fullPage: true }), contentType: "image/png" });

      // The machine brings the agent back. A new one asks for the same call anew.
      const granted = await command({ op: "next" });
      expect(granted.command.kind).toBe("retry");
      await command({ op: "resume", id: granted.command.id, keeper: "keeper-two" });
      await expect(approvals).not.toContainText("make release");
      await expect(approvals.getByRole("button", { name: "Retry" })).toHaveCount(0);
      await (loss.dead ? ask("req-2", "b".repeat(64)) : ask("req-1", "a".repeat(64)));
      await expect(approvals).toContainText("1 waiting for you");
      await page.waitForTimeout(700);
      // One press is one answer: both buttons are off while it is on its way.
      let pass = () => {};
      const held = new Promise<void>((done) => (pass = done));
      let sent = 0;
      await page.route("**/approvals", async (r) => { if (r.request().method() === "POST") { sent++; await held; } await r.continue(); });
      const deny = approvals.getByRole("button", { name: "Deny", exact: true });
      await approvals.getByRole("button", { name: "Allow once" }).click();
      await expect(approvals.getByRole("button", { name: "Allow once" })).toBeDisabled();
      await expect(deny).toBeDisabled();
      await deny.click({ force: true });
      pass();
      await expect(approvals).toContainText("Waiting for the runner to pass it on");
      expect(sent).toBe(1);
    } finally {
      await revokeMachineAPI(request, machine.id);
    }
  });
}
