// covers: internal/orchestrator/views
import { expect, test } from "./user";
import { createProjectAPI, createTaskAPI, inTheme, pairRunnerAPI, revokeMachineAPI, uniqueName } from "./helpers";

// The owner turns the orchestrator on, its run works through the MCP server, and
// the card of the project says what it did. The machine and the agent are played
// by the test. A new user, so nothing is shared with other tests.
test.use({ storageState: { cookies: [], origins: [] } });

const SESSION = "12345678-1234-4000-8000-123456789abc";
const lower = (prefix: string): string => uniqueName(prefix).toLowerCase();

test("the orchestrator card lists its runs with what each one did", async ({ page }, info) => {
  test.setTimeout(180000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${lower("orch")}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Orch"));
  const goal = await createTaskAPI(request, project, "Ship the parser");
  const machine = await pairRunnerAPI(request, lower("studio"), undefined, { pipelines: ["auto@v1", "claude-session@v1"], orchestrates: true, maxRuns: 1 });
  // The answers are not printed: a leased run carries tokens.
  const send = async (path: string, epoch: number, data: object = {}) => {
    const r = await request.post(`/api/runner/v1/${path}`, { headers: { Authorization: `Bearer ${machine.token}`, "X-Run-Lease-Epoch": String(epoch) }, data, timeout: 45000 });
    expect([200, 204], path).toContain(r.status());
    return r.status() === 200 ? r.json() : null;
  };
  try {
    await page.goto(`/projects/${project}/settings/orchestrator`);
    await page.locator("#orch-on").check();
    await page.locator("#orch-goal").fill(goal.key);
    await page.locator("#orch-daily").fill("5");
    await page.locator("#orchestrator-form").getByRole("button", { name: /save/i }).click();
    await expect(page.locator("#orchestrator-form")).toContainText("Saved");

    let run: any = null;
    await expect.poll(async () => (run = await send("lease", 0))?.id ?? "", { timeout: 90000 }).not.toBe("");
    const tell = (path: string, data: object) => send(`runs/${run.id}/${path}`, run.leaseEpoch, data);
    await tell("report", { state: "running", sessionID: SESSION, keeperSession: true });

    await page.goto(`/projects/${project}`);
    const card = page.locator("#project-orchestrator");
    const row = card.getByRole("list", { name: "runs" }).locator("> li").first();
    await expect(row).toContainText("running");
    await expect(row).toContainText("woken by: turned on");

    await row.locator("a").first().focus();
    let seq = 0;
    const event = (e: object) => tell("events", { lastSeq: ++seq, events: [{ ...e, seq, time: new Date().toISOString() }] });
    const call = async (name: string, args: object): Promise<boolean> => {
      const r = await request.post("/mcp", {
        headers: { Authorization: `Bearer ${run.mcpToken}`, Accept: "application/json, text/event-stream" },
        data: { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } },
      });
      const body = await r.text();
      const { result } = JSON.parse(/^data: (.*)$/m.exec(body)?.[1] ?? body);
      // The computer sends what its agent did; the log is read from that.
      const id = `call-${seq}`;
      await event({ kind: "tool_use", tool: { id, name: `mcp__iamhero__${name}`, input: args } });
      await event({ kind: "tool_result", tool: { id, output: result.content[0].text, is_error: !!result.isError } });
      return !result.isError;
    };
    expect(await call("get_task", { task_key: goal.key })).toBe(true);
    expect(await call("assign_task", { task_key: goal.key, session_id: "no-such-session", text: "yours", note: "rule 4" })).toBe(false);
    const project_key = goal.key.split("-")[0];
    // Its own settings are not its to read or to change.
    expect(await call("orchestrator_settings", { project_key })).toBe(false);
    expect(await call("update_orchestrator", { project_key, executors: 9 })).toBe(false);
    expect(await call("create_task", { project_key, title: "Write the release notes" })).toBe(true);
    expect(await call("wal_append", { project_key, title: "Filed the release notes" })).toBe(true);

    const answer = [`- **Hand-outs:** none, ${goal.key} waits`, "- **Holds:** none", "- one", "- two", "- three", "- the sixth line"].join("\n");
    const long = Array.from({ length: 55 }, (_, i) => `- part ${i + 1}`).join("\n");
    await event({ kind: "sent", text: "word ".repeat(350) + "end" });
    await event({ kind: "text", text: `first${"\n".repeat(20)}last line` }); // many lines that show as two
    await event({ kind: "sent", text: long });
    await event({ kind: "text", text: answer });
    await event({ kind: "turn_end", turn: { text: answer, cost_usd: 0.18 } });
    await event({ kind: "stopped", text: "stop" });
    await event({ kind: "exited" });
    await tell("report", { state: "exited", sessionID: SESSION, exitCode: 0 });
    await tell("report", { state: "cleaned", sessionID: SESSION });

    // The open card shows it by itself, and the focus stays where it is.
    await expect(row).toContainText("wrote in the WAL Filed the release notes", { timeout: 90000 });
    await expect(row).toContainText(/refused: assign task \S+\s.*session/);
    await expect(row).toContainText(/created \S+-2\s+Write the release notes/);
    await expect(row).not.toContainText("get task");
    await expect(row).not.toContainText("changed no");

    await expect(row.locator("a").first()).toBeFocused();

    await expect(row).not.toContainText("running", { timeout: 30000 });
    await expect(row).not.toContainText("being read");
    await expect(row).not.toContainText("INCOMPLETE");
    await expect(row).toContainText(/UTC\s*\d+(m\d+)?s/);

    for (const width of [1440, 390]) for (const theme of ["dark", "light"] as const) {
      // High enough for the whole card: a sticky bar would cover it in the picture.
      await page.setViewportSize({ width, height: 1400 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
      await info.attach(`log-${width}-${theme}`, { body: await inTheme(page, theme, () => card.screenshot()), contentType: "image/png" });
    }

    await card.locator("#orchestrator-wal").click();
    await expect(page.locator("#wal-live")).toContainText("Filed the release notes");
    await expect(page.locator("#wal-live .t-wal-author")).toContainText("orchestrator of");
    await page.goBack();
    await row.locator("a").first().click();
    await expect(page).toHaveURL(new RegExp(`/runner-sessions/${run.id}`));

    // The page of the run: what woke it, its answer and its cost are on top.
    const main = page.locator("main");
    const top = main.locator("section.t-panel").first();
    await expect(top).toContainText(/Woken by\s*turned on[\s\S]*Final answer[\s\S]*the sixth line[\s\S]*Cost\s*\$0\.18/);
    await expect(top.locator("strong", { hasText: "Hand-outs:" })).toBeVisible();
    // Its text is once in the events, in full, and the end is one row.
    const events = page.locator("#runner-session");
    await expect(events.getByText("the sixth line")).toHaveCount(1);
    await expect(events.getByText("the sixth line")).toBeVisible();
    await expect(events).toContainText("ended (stopped)");
    await expect(events).not.toContainText("exited");
    // Only the long text is folded, at its end.
    const parts = events.locator(".t-clip", { hasText: "part 55" });
    const [more, words] = [parts.locator("summary"), parts.locator(".t-clip-text")];
    await expect(more).toHaveText("+40 lines", { useInnerText: true });
    const height = async () => Math.round((await words.boundingBox())!.height / 18);
    await expect(more).toBeVisible();
    expect(await height(), "lines that are shown").toBe(15);
    for (const width of [1280, 768, 375, 1280]) for (const theme of ["dark", "light"] as const) {
      await page.setViewportSize({ width, height: 900 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
      // A few long lines fit on a wide page and are folded on a narrow one.
      await expect(events.locator(".t-clip", { hasText: "word word" }).locator("summary")).toBeVisible({ visible: width < 1280 });
      await expect(events.locator(".t-clip", { hasText: "last line" }).locator("summary")).toBeHidden();
      await info.attach(`run-${width}-${theme}`, { body: await inTheme(page, theme, () => page.screenshot({ fullPage: true })), contentType: "image/png" });
    }
    // The focus on a switch that goes away stays at its text.
    const wide = events.locator(".t-clip", { hasText: "word word" });
    await page.setViewportSize({ width: 375, height: 900 });
    await expect(wide.locator("summary")).toBeVisible(); // focus() on a hidden one does nothing
    await wide.locator("summary").focus();
    await expect(wide.locator("summary")).toBeFocused();
    await page.setViewportSize({ width: 1280, height: 900 });
    await expect(wide.locator("summary")).toBeHidden();
    await expect(wide.locator(".t-clip-text")).toBeFocused();
    // Narrow again: folded, and the fade does not hide the focus outline.
    await page.setViewportSize({ width: 375, height: 900 });
    await expect(wide.locator("summary")).toBeVisible();
    await expect(wide.locator(".t-clip-text")).toBeFocused();
    await expect(wide.locator(".t-clip-text")).toHaveCSS("mask-image", "none");
    await page.setViewportSize({ width: 1280, height: 900 });
    await more.click();
    expect(await height()).toBe(55);
    // From its end, "show less" goes back to the start of the text.
    await more.click();
    expect(await height()).toBe(15);
    await expect(events.locator("li", { hasText: "part 55" }).locator("b").first()).toBeInViewport();
    await expect(more).toBeFocused();
  } finally {
    await revokeMachineAPI(request, machine.id);
  }
});
