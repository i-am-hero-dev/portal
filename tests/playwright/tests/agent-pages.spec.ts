// covers: internal/agentevent/views internal/runner/views/session_list.go
import type { APIRequestContext, Page } from "@playwright/test";
import { expect, test } from "./user";
import { randomUUID } from "crypto";
import { createProjectAPI, createTaskAPI, deleteProjectAPI, sendHookAPI, uniqueName } from "./helpers";

// A session that works in a folder of its own and whose channel is connected,
// so its row has the message field.
async function liveSession(request: APIRequestContext, name: string, id: string = randomUUID()): Promise<string> {
  await sendHookAPI(request, { session_id: id, hook_event_name: "UserPromptSubmit", cwd: `/work/${id}`, _iamhero: { session_name: name, start_dir: `/work/${id}` } });
  const asked = await request.get(`/api/v1/agent-messages?session_id=${id}&via=channel`);
  expect(asked.ok(), await asked.text()).toBeTruthy();
  return id;
}
const row = (page: Page, id: string) => page.locator(`#sess-${id}`);
const field = (page: Page, id: string) => page.locator(`#smsg-${id}`);
// A line is one row; its details come when it is opened.
const open = async (page: Page, ...ids: string[]) => {
  for (const id of ids) {
    await page.locator(`#srow-btn-${id}`).click();
    await expect(page.locator(`#sdetin-${id}`)).toBeVisible();
  }
};
const refresh = async (page: Page, event: string) => {
  const answered = page.waitForResponse((r) => new URL(r.url()).pathname === "/sessions" && r.ok());
  await page.evaluate((name) => document.body.dispatchEvent(new CustomEvent(name)), event);
  await answered;
  await page.waitForTimeout(300);
};

test.describe("Sessions page while agents work", () => {
  test("a message being typed keeps focus and text, also when another session gets its own", async ({ page, request }) => {
    const [a, b] = [await liveSession(request, "session a"), await liveSession(request, "session b")];
    await page.goto("/sessions");
    await open(page, a, b);
    await field(page, a).click();
    await field(page, a).pressSequentially("not sent yet");
    await page.evaluate(() => ["poll-30s", "sessions-sent"].forEach((name) => document.body.dispatchEvent(new CustomEvent(name))));
    await page.waitForTimeout(1500);
    await expect(field(page, a)).toBeFocused();
    await expect(field(page, a)).toHaveValue("not sent yet");

    await field(page, b).fill("please go on");
    await field(page, b).press("Enter");
    await expect(row(page, b).getByText("please go on")).toBeVisible();
    await expect(field(page, b)).toBeFocused();
    await expect(field(page, b)).toHaveValue("");
    await expect(field(page, a)).toHaveValue("not sent yet");

    await row(page, b).locator("summary", { hasText: "rename" }).click();
    await page.locator(`#stitle-${b}`).fill("my name for it");
    await page.keyboard.press("Enter");
    await expect(row(page, b).getByText("my name for it", { exact: true }).first()).toBeVisible();
    await expect(row(page, b).locator("summary", { hasText: "rename" })).toBeFocused();
    await expect(field(page, a)).toHaveValue("not sent yet");
  });

  // Codex ids start with "codex-01": their first characters name no session.
  test("a draft stays with its Codex session when another one gets a message", async ({ page, request }) => {
    const codex = () => `codex-01${randomUUID().slice(2)}`;
    const [a, b] = [await liveSession(request, "codex a", codex()), await liveSession(request, "codex b", codex())];
    await page.goto("/sessions");
    await open(page, a, b);
    for (const [sent, kept] of [[a, b], [b, a]]) {
      await field(page, kept).fill(`draft for ${kept}`);
      await field(page, sent).fill(`message to ${sent}`);
      const posted = page.waitForRequest((r) => r.method() === "POST");
      await field(page, sent).press("Enter");
      expect(new URL((await posted).url()).pathname).toBe(`/sessions/${sent}/messages`);
      await expect(row(page, sent).getByText(`message to ${sent}`)).toBeVisible();
      await expect(field(page, sent)).toHaveValue("");
      await expect(field(page, sent)).toBeFocused();
      await expect(field(page, kept)).toHaveValue(`draft for ${kept}`);
      await field(page, kept).fill("");
    }
    const ids = await page.evaluate(() => Array.from(document.querySelectorAll("[id]"), (el) => el.id));
    expect(ids.filter((id, i) => ids.indexOf(id) !== i)).toEqual([]);
  });

  test("the row being read stays in place when one above it grows", async ({ page, request }) => {
    const ids: string[] = [];
    for (let i = 0; i < 14; i++) ids.push(await liveSession(request, `reader ${i}`));
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.goto("/sessions");
    await open(page, ids[13], ids[3]);
    // The newest session is on top, so the first one made is far below it.
    const read = row(page, ids[2]);
    await read.evaluate((el) => el.scrollIntoView({ block: "center" }));
    const before = (await read.boundingBox())!.y;
    const sent = await request.post(`/sessions/${ids[13]}/messages`, { form: { text: "one\ntwo\nthree\nfour\nfive\nsix" } });
    expect(sent.ok(), await sent.text()).toBeTruthy();
    await refresh(page, "poll-30s");
    await expect(row(page, ids[13]).getByText("six")).toBeAttached();
    await page.waitForTimeout(300);
    expect(Math.abs((await read.boundingBox())!.y - before)).toBeLessThanOrEqual(2);

    // On top of the page nothing is held: a session that comes first shows.
    await page.evaluate(() => scrollTo(0, 0));
    await sendHookAPI(request, { session_id: ids[1], hook_event_name: "Notification", cwd: `/work/${ids[1]}` });
    await refresh(page, "poll-30s");
    expect(await page.evaluate(() => scrollY)).toBe(0);
    await expect(page.locator("#sessions-list li.t-srow").first()).toHaveAttribute("id", `sess-${ids[1]}`);

    // A link with the focus whose row moves up does not take the page along.
    const link = row(page, ids[3]).locator("summary", { hasText: "rename" });
    await link.focus();
    await link.evaluate((el) => el.scrollIntoView({ block: "center" }));
    const scrolled = await page.evaluate(() => scrollY);
    expect(scrolled).toBeGreaterThan(300);
    await sendHookAPI(request, { session_id: ids[3], hook_event_name: "Notification", cwd: `/work/${ids[3]}` });
    await refresh(page, "poll-30s");
    expect(await page.evaluate(() => scrollY)).toBeGreaterThan(scrolled / 2);
  });

  test("a message that got no answer says so, stays in its field and can be sent again", async ({ page, request }) => {
    const [a, b] = [await liveSession(request, "session a"), await liveSession(request, "session b")];
    await page.goto("/sessions");
    await open(page, a, b);
    await field(page, a).fill("first words");
    await page.route("**/messages", (route) => route.abort());
    await field(page, b).fill("please go on");
    await field(page, b).press("Enter");
    await expect(row(page, b).getByText("No answer from the server")).toBeVisible();
    await expect(field(page, b)).toHaveValue("please go on");
    await page.unroute("**/messages");
    await field(page, b).press("Enter");
    await expect(row(page, b).locator("li", { hasText: "please go on" })).toBeVisible();
    await expect(field(page, b)).toHaveValue("");
    await expect(field(page, a)).toHaveValue("first words");
  });

  for (const width of [2560, 1280, 390]) {
    test(`a refresh that fails does not move what is read (${width} px)`, async ({ page, request }) => {
      const ids: string[] = [];
      for (let i = 0; i < 12; i++) ids.push(await liveSession(request, `failing ${i}`));
      await page.setViewportSize({ width, height: 400 });
      await page.goto("/sessions");
      const read = row(page, ids[4]);
      await read.evaluate((el) => el.scrollIntoView({ block: "center" }));
      // Only a scrolled page can stay in place when a line appears above.
      expect(await page.evaluate(() => scrollY)).toBeGreaterThan(40);
      const before = (await read.boundingBox())!.y;
      await page.route("**/sessions", (route) => route.fulfill({ status: 500 }));
      await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("poll-30s")));
      await expect(page.locator("#sessions-list").getByText("Request failed (500)")).toBeAttached();
      await page.waitForTimeout(300);
      expect(Math.abs((await read.boundingBox())!.y - before)).toBeLessThanOrEqual(2);
    });
  }

  test("text for a session that ended meanwhile stays in sight", async ({ page, request }) => {
    const c = await liveSession(request, "ended before");
    await sendHookAPI(request, { session_id: c, hook_event_name: "SessionEnd", cwd: `/work/${c}` });
    const [a, b] = [await liveSession(request, "ends soon"), await liveSession(request, "goes on")];
    await page.goto("/sessions");
    await open(page, a, b);
    await field(page, a).fill("not sent yet");
    await sendHookAPI(request, { session_id: a, hook_event_name: "SessionEnd", cwd: `/work/${a}` });
    await field(page, b).fill("please go on");
    await field(page, b).press("Enter");
    await expect(page.locator("#sessions-idle").locator(`#sess-${a}`)).toHaveCount(1);
    await expect(field(page, a)).toBeVisible();
    await expect(field(page, a)).toHaveValue("not sent yet");
    // Its details wait while it holds text; the next visit has no form for it.
    await page.reload();
    await expect(field(page, a)).toHaveValue("not sent yet");
    await expect(row(page, a).getByText("Your text was not sent")).toBeVisible();
    await expect(row(page, a).getByRole("button", { name: "Send" })).toHaveCount(0);
    // It does not hold the list, and a row folded by the person stays folded.
    await page.locator("#sessions-h").click(); // the person leaves the field of the other session
    await refresh(page, "poll-30s");
    await expect(field(page, a)).toHaveValue("not sent yet");
    // Reading the row below, with the text above the screen: it does not move
    // (WebKit has no scroll anchoring of its own).
    await page.addStyleTag({ content: "* { overflow-anchor: none; } body { padding-bottom: 2000px; }" });
    await row(page, c).evaluate((el) => scrollBy(0, el.getBoundingClientRect().top - document.querySelector(".t-top")!.getBoundingClientRect().bottom + 2));
    const before = (await row(page, c).boundingBox())!.y;
    for (let i = 0; i < 2; i++) await refresh(page, "poll-30s");
    expect(Math.abs((await row(page, c).boundingBox())!.y - before)).toBeLessThanOrEqual(2);
    await page.locator(`#srow-btn-${a}`).click();
    await expect(field(page, a)).toBeHidden();
    await refresh(page, "poll-30s");
    await expect(field(page, a)).toBeHidden();
    await page.locator(`#srow-btn-${a}`).click();
    await field(page, a).fill("");
    await page.locator("#idle-h").evaluate((el) => el.scrollIntoView({ block: "center" }));
    await page.locator("#sessions-list .t-idle-list").click({ position: { x: 2, y: 2 } });
    await refresh(page, "poll-30s");
    await expect(page.locator(`#srow-btn-${a}`)).toBeVisible();
    await expect(field(page, a)).toBeHidden();
  });

  test("what is typed while a message is on its way stays, the sent part does not", async ({ page, request }) => {
    const id = await liveSession(request, "session a");
    await page.goto("/sessions");
    await open(page, id);
    await page.route("**/sessions/*/messages", async (route) => {
      await new Promise((done) => setTimeout(done, 700));
      await route.continue();
    });
    await field(page, id).fill("first");
    const answered = page.waitForResponse((r) => r.request().method() === "POST" && r.url().includes("/sessions/"));
    await field(page, id).press("Enter");
    await field(page, id).pressSequentially(" more");
    await answered;
    await expect(field(page, id)).toHaveValue("more");
    await page.reload();
    await expect(field(page, id)).toHaveValue("more");
  });

  test("a message sent just before leaving the page does not come back", async ({ page, request }) => {
    const id = await liveSession(request, "session a");
    await page.goto("/sessions");
    await open(page, id);
    await page.route("**/sessions/*/messages", async (route) => {
      await new Promise((done) => setTimeout(done, 1000));
      await route.continue();
    });
    await field(page, id).fill("first");
    const answered = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/messages"));
    await field(page, id).press("Enter");
    await page.locator("#gtd-sidebar a[href='/inbox']").first().click();
    await expect(page).toHaveURL(/\/inbox/);
    expect((await answered).ok()).toBe(true);
    await page.locator("#gtd-sidebar a[href='/sessions']").first().click();
    await open(page, id);
    await expect(row(page, id).getByText("first", { exact: true }).first()).toBeAttached();
    await expect(field(page, id)).toHaveValue("");
  });

  test("a message typed and not sent is there after Back, a sent one is not", async ({ page, request }) => {
    const [a, b] = [await liveSession(request, "session a"), await liveSession(request, "session b")];
    await page.goto("/sessions");
    await open(page, a, b);
    await field(page, a).fill("not sent yet");
    await field(page, b).fill("please go on");
    await field(page, b).press("Enter");
    await expect(row(page, b).getByText("please go on")).toBeVisible();
    await page.locator("#gtd-sidebar a[href='/inbox']").first().click();
    await expect(page).toHaveURL(/\/inbox/);
    await page.goBack();
    await expect(field(page, a)).toHaveValue("not sent yet");
    await expect(field(page, b)).toHaveValue("");
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("poll-30s")));
    await page.waitForTimeout(800);
    await expect(field(page, a)).toHaveValue("not sent yet");
    // Its session ended: the row is folded away, the text is not.
    await sendHookAPI(request, { session_id: a, hook_event_name: "SessionEnd", cwd: `/work/${a}` });
    await page.reload();
    await expect(field(page, a)).toBeVisible();
    await expect(field(page, a)).toHaveValue("not sent yet");
    await expect(field(page, b)).toHaveValue("");
    await field(page, a).fill("");
    await page.reload();
    await expect(page.locator(`#srow-${a}`)).not.toHaveAttribute("open", "");
  });

  // A session is stuck only after minutes of silence, so its Release form is put
  // into the row here (its real markup: stuck_test.go); the answer is the real detail.
  test("after Release the focus is on the row, or on the Idle line that holds it", async ({ page, request }) => {
    const id = await liveSession(request, "is released");
    const release = async () => {
      await page.goto(`/sessions?s=${id}`);
      await expect(page.locator(`#sdetin-${id}`)).toBeVisible();
      await page.locator(`#sdetin-${id}`).evaluate((el, full) => {
        const form = document.createElement("form");
        for (const [k, v] of Object.entries({ "data-focus-after": `stitle-btn-${full}`, "hx-post": "/sessions/x/stuck/release", "hx-target": "closest .t-sdet-in", "hx-swap": "outerHTML", "hx-disabled-elt": "find button", "data-say-unsent": "" })) form.setAttribute(k, v);
        form.append(Object.assign(document.createElement("button"), { type: "submit", id: "srelease-x", textContent: "Release task" }));
        el.append(form);
        (window as unknown as { htmx: { process(el: Element): void } }).htmx.process(form);
      }, id);
      return page.getByRole("button", { name: "Release task" });
    };
    // It fails: the row says so and the button has the focus for the next try.
    await page.route("**/stuck/release", (route) => route.abort());
    const first = await release();
    await first.press("Enter");
    await expect(row(page, id).getByText("No answer from the server")).toBeVisible();
    await expect(first).toBeFocused();
    await page.unroute("**/stuck/release");
    await page.route("**/stuck/release", async (route) => route.fulfill({ response: await page.request.get(`/sessions/${id}/detail`), headers: { "content-type": "text/html", "HX-Trigger-After-Settle": "sessions-sent" } }));
    await first.press("Enter");
    await expect(page.locator(`#stitle-btn-${id}`)).toBeFocused();
    await refresh(page, "poll-30s"); // the focus there does not hold the list

    const button = await release();
    await sendHookAPI(request, { session_id: id, hook_event_name: "SessionEnd", cwd: `/work/${id}` });
    await button.press("Enter");
    await expect(page.locator("#sessions-idle-btn")).toBeFocused();
  });

  test("a line opens by its address, loads once, and the list keeps it open", async ({ page, request }) => {
    const [a, b] = [await liveSession(request, "session a"), await liveSession(request, "session b")];
    await sendHookAPI(request, { session_id: a, hook_event_name: "PostToolUse", tool_name: "Bash", cwd: `/work/${a}`, tool_input: { command: "echo '<img src=x>'" } });
    const asked: string[] = [];
    page.on("request", (r) => { if (r.url().endsWith("/detail")) asked.push(new URL(r.url()).pathname); });
    await page.goto("/sessions");
    await page.waitForTimeout(500);
    expect(asked, "the page loads only the lines").toEqual([]);
    await open(page, a);
    await expect(page).toHaveURL(new RegExp(`\\?s=${a}$`));
    await expect(page.locator(`#slog-${a} li`).first()).toContainText("echo '<img src=x>'");
    await refresh(page, "sessions-sent");
    await expect(page.locator(`#sdetin-${a}`)).toBeVisible();
    expect(asked).toEqual([`/sessions/${a}/detail`]);

    await page.reload();
    await expect(page.locator(`#sdetin-${a}`)).toBeVisible();
    await expect(page.locator(`#sdetin-${b}`)).toHaveCount(0);
    await page.locator(`#srow-btn-${a}`).click();
    await expect(page).toHaveURL(/\/sessions$/);
    await page.goto("/sessions?s=not-there");
    await expect(page.getByText("The session of this link is not listed")).toBeVisible();

    // A folded group stays folded.
    const group = page.locator("details.t-sgrp", { has: page.locator(`#sess-${b}`) });
    await group.locator(":scope > summary").click();
    await refresh(page, "poll-30s");
    await expect(row(page, b)).toBeHidden();
  });

  test("details that do not come say so in their line, RETRY and a second opening ask again", async ({ page, request }) => {
    const id = await liveSession(request, "session a");
    await page.route("**/detail", (route) => route.fulfill({ status: 500, body: "" }));
    await page.goto("/sessions");
    await page.locator(`#srow-btn-${id}`).click();
    const said = page.locator(`#sdet-${id} > .t-form-error`);
    await expect(said).toContainText("The session could not be loaded");
    await expect(page.locator("#sessions-list .t-form-error"), "in no other place").toHaveCount(1);
    await said.getByRole("button", { name: "RETRY" }).click();
    await expect(said.getByRole("button", { name: "RETRY" })).toBeFocused();
    await page.locator(`#srow-btn-${id}`).click();
    await page.unroute("**/detail");
    await page.locator(`#srow-btn-${id}`).click();
    await expect(page.locator(`#sdetin-${id}`)).toBeVisible();
    await expect(said).toHaveCount(0);
  });

  test("a log read half-way stays there when the list or the details refresh", async ({ page, request }) => {
    const id = await liveSession(request, "session a");
    for (let i = 0; i < 40; i++) await sendHookAPI(request, { session_id: id, hook_event_name: "PostToolUse", tool_name: "Bash", cwd: `/work/${id}`, tool_input: { command: `make step-${i}` } });
    await page.goto("/sessions");
    await open(page, id);
    const log = page.locator(`#slog-${id}`);
    await log.evaluate((el) => { el.scrollTop = 150; });
    await refresh(page, "sessions-sent");
    expect(await log.evaluate((el) => el.scrollTop)).toBe(150);
    const again = page.waitForResponse((r) => r.url().endsWith("/detail"));
    await refresh(page, "poll-30s");
    await again;
    await page.waitForTimeout(300);
    expect(await log.evaluate((el) => el.scrollTop)).toBe(150);
  });

  test("a narrow line says when the session was last seen, and nothing scrolls sideways", async ({ page, request }) => {
    const id = await liveSession(request, "a session with quite a long name that wraps");
    await page.goto("/sessions");
    for (const width of [390, 768, 800, 899, 900, 1024]) {
      await page.setViewportSize({ width, height: 800 });
      await expect(page.locator(`#srow-btn-${id} .t-sl-ago`)).toBeInViewport();
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `at ${width} px`).toBeLessThanOrEqual(width);
    }
  });

  test("typing goes on without a break while the list refreshes", async ({ page, request }) => {
    const id = await liveSession(request, "session a");
    await page.goto("/sessions");
    await open(page, id);
    await field(page, id).pressSequentially("one two");
    await page.keyboard.press("ArrowLeft");
    await refresh(page, "sessions-sent");
    await expect(field(page, id)).toBeFocused();
    await page.keyboard.type("X");
    await expect(field(page, id)).toHaveValue("one twXo");
  });
});

test.describe("Transcript of a session on its task", () => {
  let projectId: string;
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Agnt"));
  });
  test.afterEach(async ({ request }) => deleteProjectAPI(request, projectId));

  test("stays open with the turns loaded, through pushes and the refresh dot", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    const id = randomUUID();
    await sendHookAPI(request, { session_id: id, hook_event_name: "PostToolUse", tool_name: "mcp__iamhero__claim_task", tool_input: { task_key: task.key }, tool_response: {}, cwd: `/work/${id}` });
    const at = new Date(Date.now() + 1000).toISOString();
    const turns = Array.from({ length: 80 }, (_, i) => ({ at, role: "assistant", text: `answer ${i}` }));
    const stored = await request.post("/api/v1/agent-sessions/transcript", { data: { session_id: id, event: "Stop", turns } });
    expect(stored.ok(), await stored.text()).toBeTruthy();

    await page.setViewportSize({ width: 1400, height: 800 });
    await page.goto(`/tasks/${task.id}`);
    await page.locator("#stab-sessions").click();
    const session = page.locator("#task-sheet details.t-sess");
    await session.locator("summary").first().click();
    const list = session.locator("ol.t-tr > li");
    await expect(list).toHaveCount(50);
    await session.getByRole("button", { name: "Load more" }).focus();
    await page.keyboard.press("Enter");
    await expect(list).toHaveCount(80);
    // The button is gone; the keyboard goes on at the turns it brought.
    await expect(session.locator("ol.t-tr").nth(1)).toBeFocused();

    await page.evaluate((t) => document.body.dispatchEvent(new CustomEvent(`agent-activity-${t}`)), task.id);
    await page.waitForTimeout(1000);
    await expect(list).toHaveCount(80);
    const answered = page.waitForResponse((r) => r.url().includes("/sheet?tab=sessions"));
    await page.locator('[data-fresh-target="#task-sheet"]').click();
    await answered;
    await page.waitForTimeout(300);
    await expect(list.nth(79)).toBeVisible();

    // The agent went on: the last page asks for what came since.
    await session.getByRole("button", { name: "Load new turns" }).click();
    await expect(session.getByRole("button", { name: "No new turns yet" })).toBeVisible();
    const more = await request.post("/api/v1/agent-sessions/transcript", { data: { session_id: id, event: "Stop", turns: [...turns, { at, role: "assistant", text: "the newest answer" }] } });
    expect(more.ok(), await more.text()).toBeTruthy();
    await page.route("**/turns*", (route) => route.abort());
    await session.getByRole("button", { name: "No new turns yet" }).focus();
    await page.keyboard.press("Enter");
    const failed = session.locator("form", { has: page.getByRole("button", { name: "No new turns yet" }) }).getByRole("alert");
    await expect(failed).toHaveText("No answer from the server: try again.");
    await page.unroute("**/turns*");
    await page.route("**/turns*", (route) => route.fulfill({ status: 500 }));
    await page.keyboard.press("Enter");
    await expect(failed).toContainText("Request failed (500)");
    await page.unroute("**/turns*");
    await page.keyboard.press("Enter");
    await expect(session.getByText("the newest answer")).toBeVisible();
    await expect(list).toHaveCount(81);
    await expect(failed).toHaveCount(0);
    // The row of the session says the new number too.
    await expect(session.locator("summary").first()).toContainText("81 turns");
    await expect(session.getByText("81 turns").last()).toBeVisible();
    await expect(session.locator("ol.t-tr").last()).toBeFocused();
  });

  for (const width of [1280, 390]) {
    test(`a load that fails keeps its button on the screen (${width} px)`, async ({ page, request }) => {
      const task = await createTaskAPI(request, projectId, "Read what the agent did");
      const id = randomUUID();
      await sendHookAPI(request, { session_id: id, hook_event_name: "PostToolUse", tool_name: "mcp__iamhero__claim_task", tool_input: { task_key: task.key }, tool_response: {}, cwd: `/work/${id}` });
      const at = new Date(Date.now() + 1000).toISOString();
      const turns = Array.from({ length: 40 }, (_, i) => ({ at, role: "assistant", text: `answer ${i}` }));
      const stored = await request.post("/api/v1/agent-sessions/transcript", { data: { session_id: id, event: "Stop", turns } });
      expect(stored.ok(), await stored.text()).toBeTruthy();
      await page.setViewportSize({ width, height: 700 });
      await page.goto(`/tasks/${task.id}`);
      if (width < 1280) await page.locator(".t-sheet-toggle").first().click();
      await page.locator("#stab-sessions").click();
      const session = page.locator("#task-sheet details.t-sess");
      await session.locator("summary").first().click();
      const button = session.getByRole("button", { name: "Load new turns" });
      await button.waitFor();
      for (const answer of ["abort", "500"]) {
        // The button stands on the bottom edge of the sheet, where the message pushes it out.
        await button.evaluate((el) => el.scrollIntoView({ block: "end" }));
        await page.route("**/turns*", (route) => (answer === "abort" ? route.abort() : route.fulfill({ status: 500 })));
        await button.click();
        await expect(session.locator("form").getByRole("alert")).toBeVisible();
        await expect(button).toBeInViewport({ ratio: 1 });
        await expect(session.locator("form").getByRole("alert")).toBeInViewport({ ratio: 1 });
        await page.unroute("**/turns*");
        await button.click();
        await expect(session.getByRole("button", { name: "No new turns yet" })).toBeVisible();
        await page.reload();
        if (width < 1280) await page.locator(".t-sheet-toggle").first().click();
        await page.locator("#stab-sessions").click();
        if (!(await session.evaluate((el) => (el as HTMLDetailsElement).open))) await session.locator("summary").first().click();
        await button.waitFor();
      }
    });
  }

  test("says that it failed to load and loads on RETRY", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    const id = randomUUID();
    await sendHookAPI(request, { session_id: id, hook_event_name: "PostToolUse", tool_name: "mcp__iamhero__claim_task", tool_input: { task_key: task.key }, tool_response: {}, cwd: `/work/${id}` });
    const turns = [{ at: new Date(Date.now() + 1000).toISOString(), role: "assistant", text: "the only answer" }];
    const stored = await request.post("/api/v1/agent-sessions/transcript", { data: { session_id: id, event: "Stop", turns } });
    expect(stored.ok(), await stored.text()).toBeTruthy();
    await page.setViewportSize({ width: 1400, height: 800 });
    await page.goto(`/tasks/${task.id}`);
    await page.locator("#stab-sessions").click();
    await page.route("**/turns*", (route) => route.abort());
    const session = page.locator("#task-sheet details.t-sess");
    await session.locator("summary").first().click();
    await expect(session.getByText("Couldn't load the transcript")).toBeVisible();
    await expect(session.getByText("loading…")).toBeHidden();
    // It fails again: the button keeps the focus, and the console stays clean.
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(String(e)));
    const retry = session.getByRole("button", { name: "RETRY" });
    await retry.focus();
    await page.keyboard.press("Enter");
    await expect(retry).toBeFocused();
    await page.waitForTimeout(300);
    expect(errors).toEqual([]);
    await page.unroute("**/turns*");
    await page.keyboard.press("Enter");
    await expect(session.getByText("the only answer")).toBeVisible();
    await expect(session.getByText("Couldn't load the transcript")).toHaveCount(0);
    // The keyboard goes on in the block that came, not at the top of the page.
    expect(await session.evaluate((el) => el.contains(document.activeElement))).toBe(true);
  });

  test("questions that failed to load do not lie under the close button", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    await page.route("**/questions", (route) => route.fulfill({ status: 500 }));
    for (const width of [390, 768]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/tasks/${task.id}`);
      await page.locator(".t-sheet-toggle").first().click();
      const close = (await page.locator(".t-sheet-x").boundingBox())!;
      const line = (await page.locator("#task-sheet, .t-sheet").first().getByRole("alert").first().boundingBox())!;
      const apart = line.y >= close.y + close.height || line.x + line.width <= close.x;
      expect(apart, `${width} px: ${JSON.stringify({ line, close })}`).toBe(true);
    }
  });

  test("after RETRY the focus is on the block that came, also on one without an id", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    await page.goto(`/tasks/${task.id}`);
    await page.route("**/assistant", (route) => route.abort());
    await page.locator("#stab-assistant").click();
    const retry = page.locator("#task-sheet, .t-sheet").first().getByRole("button", { name: "RETRY" });
    await retry.focus();
    await page.unroute("**/assistant");
    await page.keyboard.press("Enter");
    await expect(retry).toHaveCount(0);
    await expect.poll(() => page.evaluate(() => document.activeElement?.tagName)).not.toBe("BODY");
  });

  test("the tabs of the task sheet, with and without sessions, by mouse and by keyboard", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    const tabs = page.locator("#task-sheet .t-stabs > *");
    for (const width of [1400, 390]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/tasks/${task.id}`);
      if (width < 1280) await page.locator(".t-sheet-toggle").first().click();
      await expect(tabs).toHaveText(["Activity", "Agent", "Assistant"]);
    }

    const id = randomUUID();
    await sendHookAPI(request, { session_id: id, hook_event_name: "PostToolUse", tool_name: "mcp__iamhero__claim_task", tool_input: { task_key: task.key }, tool_response: {}, cwd: `/work/${id}` });
    const turns = [{ at: new Date(Date.now() + 1000).toISOString(), role: "assistant", text: "done" }];
    expect((await request.post("/api/v1/agent-sessions/transcript", { data: { session_id: id, event: "Stop", turns } })).ok()).toBeTruthy();
    await page.setViewportSize({ width: 1400, height: 800 });
    await page.goto(`/tasks/${task.id}`);
    await expect(tabs).toHaveText(["Activity", "Agent", "Sessions", "Assistant"]);

    await page.locator("#stab-agent").focus();
    for (const next of ["stab-sessions", "stab-assistant"]) {
      await page.keyboard.press("Tab");
      await expect(page.locator(`#${next}`)).toBeFocused();
    }
    await page.keyboard.press("Enter");
    await expect(page.locator("#stab-assistant")).toHaveAttribute("aria-current", "page");
    await expect(page.locator("#task-raw")).toHaveCount(0);

    await page.goto(`/tasks/${task.id}/sheet?tab=debug`);
    await expect(page.locator("#stab-activity")).toHaveAttribute("aria-current", "page");
  });

  test("the way up is 44 px tall on a phone on every page of a project", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    for (const path of ["wal", "goals", "settings/workflow", "settings/watchdog", "settings/orchestrator", "settings/security-scan", "tiers/calibration"]) {
      const answer = await page.goto(`/projects/${projectId}/${path}`);
      expect(answer!.status(), path).toBe(200);
      const links = page.locator(".t-up");
      expect(await links.count(), path).toBeGreaterThan(1);
      for (const link of await links.all()) expect((await link.boundingBox())!.height, path).toBeGreaterThanOrEqual(44);
    }
  });

  test("the tabs of the sheet stand beside its close button on a phone", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "Read what the agent did");
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(`/tasks/${task.id}`);
    await page.locator(".t-sheet-toggle").first().click();
    const close = (await page.locator(".t-sheet-x").boundingBox())!;
    const last = page.locator(".t-stabs > *").last();
    await expect(last).toBeVisible();
    const tab = (await last.boundingBox())!;
    expect(tab.y).toBeLessThan(10);
    expect(close.x - (tab.x + tab.width)).toBeGreaterThanOrEqual(0);
    expect(close.x - (tab.x + tab.width)).toBeLessThan(12);
  });
});
