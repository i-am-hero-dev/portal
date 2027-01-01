// covers: internal/task/views/task_detail* internal/epicqa/filing internal/task/views/task_head* internal/task/views/task_close* internal/apps/assets/layouts internal/apps/assets/css
import { expect, test } from "./user";
import {
  callToolAPI,
  cleanupTestProjects,
  createProjectAPI,
  createTaskAPI,
  deleteProjectAPI,
  listSubtasksAPI,
  pairMachineAPI,
  revokeMachineAPI,
  updateTaskAPI,
  uniqueName,
} from "./helpers";

test.describe("Task page on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });
  let projectId = "";
  let id = "";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Phn"));
    ({ id } = await createTaskAPI(request, projectId, "PhoneTask"));
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("links in a question open their page", async ({ page, request, baseURL }) => {
    const other = await createTaskAPI(request, projectId, "OtherTask");
    const task = await createTaskAPI(request, projectId, "AskTask");
    test.setTimeout(60_000);
    const machine = await pairMachineAPI(request, "alpha");
    // A run that waits for the machine has its session page already.
    await page.goto(`/tasks/${other.id}`);
    const run = await page.evaluate(async (at) => {
      const send = (path: string, form: Record<string, string>) =>
        fetch(at + path, { method: "POST", headers: { "HX-Request": "true" }, body: new URLSearchParams(form) }).then((r) => r.text());
      await send("/tags", { tag: "agent" });
      return send("/runs/hands-on", {});
    }, `/tasks/${other.id}`);
    const session = `${baseURL}/runner-sessions/${/\/runs\/([0-9a-f]{24})/.exec(run)?.[1]}?from=${"question-".repeat(10)}1`;
    const text = `Press Approve on <${session}>\n\n- [the sessions](/sessions)\n- ${other.key} and \`make run\`\n\n\`\`\`\nmake run ${"x".repeat(80)}\n\`\`\``;
    const table = `| address | cost |\n|---|---|\n| https://example.com/${"wide-".repeat(40)} | 10 |`;
    await callToolAPI(request, "ask_owner", {
      task_key: task.key,
      questions: [{ text: `${text}\n\n${table}`, why: text, tried: `See [the sessions](/sessions) and ${other.key}.`, recommended: text, owner_hands: "The answer.", kind: "access" }],
    });
    const url = `/tasks/${task.id}`;
    await page.goto(url);
    await page.getByRole("button", { name: "1 QUESTION" }).tap();
    await expect(page.locator("#task-questions .t-q-rec")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBeLessThanOrEqual(390);
    const block = page.locator("#task-questions");
    const wide = await block.evaluate((el) => [...el.querySelectorAll("a")].filter((a) => a.getBoundingClientRect().right > innerWidth).length);
    expect(wide, "the long address wraps").toBe(0);

    // Every kind of link, in the question and inside the ACCEPT form, opens a tab.
    const field = block.locator('textarea[name="answer"]');
    await field.fill("half typed");
    for (const part of [".t-q-text", ".t-q-rec"]) {
      for (const [href, want] of [[session, session], ["/sessions", /\/sessions$/], [`/t/${other.key}`, new RegExp(`/tasks/${other.id}`)]] as const) {
        const link = block.locator(`${part} a[href="${href}"]`);
        expect((await link.boundingBox())!.height, "room for a finger").toBeGreaterThanOrEqual(28);
        const tab = page.context().waitForEvent("page");
        await link.tap();
        const opened = await tab;
        await expect(opened).toHaveURL(want);
        await expect(opened.locator("h1").first()).toBeAttached();
        if (href === session) await expect(opened.getByRole("heading", { name: "Runner session" })).toBeVisible();
        await opened.close();
      }
      // Two links on neighbouring lines: each takes the taps on all of its letters.
      const own = await block.locator(`${part} li a`).evaluateAll((links) =>
        links.map((a) => {
          const r = a.getBoundingClientRect();
          const mid = r.top + r.height / 2;
          return [-10, 0, 10].every((d) => document.elementFromPoint(r.left + 4, mid + d)?.closest("a") === a);
        })
      );
      expect(own).toEqual([true, true]);
    }
    await expect(field).toHaveValue("half typed");
    expect(new URL(page.url()).pathname, "the task page stays").toBe(url);
    // The answer leaves a comment that quotes the question, table and all.
    await block.getByRole("button", { name: /^Accept the recommendation/ }).tap();
    await expect(page.locator("#comment-list table")).toHaveCount(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "the comment does not widen the page").toBeLessThanOrEqual(390);
    await revokeMachineAPI(request, machine);
  });

  // The longest question that the filing of an epic QA round asks about a gap: question and
  // proposal of 300 characters, a reason cut to 1000 and what was tried to 300, with a long
  // unbroken word, characters of several bytes and HTML markup, all text of a model.
  test("the longest question of a QA gap fits a phone", async ({ page, request }) => {
    const task = await createTaskAPI(request, projectId, "GapTask");
    const word = "ціна".repeat(30); // 120 characters, no space
    const fill = (n: number) => `${word} <b>bold</b> <img src=x onerror=alert(1)> ` + "їжак ".repeat(n);
    const cut = (s: string, n: number) => [...s].slice(0, n).join("");
    // Asked over MCP, which wants to know what only the owner can give; the filing has no such line.
    await callToolAPI(request, "ask_owner", {
      task_key: task.key,
      questions: [{ text: cut(fill(60), 300), why: cut("Contract line S1: " + fill(400), 1000), tried: cut("QA round 1, as owner: " + fill(60), 300), recommended: cut(fill(60), 300), owner_hands: "The answer.", kind: "access" }],
    });
    await page.goto(`/tasks/${task.id}`);
    await page.getByRole("button", { name: "1 QUESTION" }).tap();
    const block = page.locator("#task-questions");
    for (const part of [".t-q-text", ".t-q-why", ".t-q-rec"]) await expect(block.locator(part).first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBeLessThanOrEqual(390);
    await expect(block.locator("img"), "markup is shown as text").toHaveCount(0);
    await expect(block.locator(".t-q-text")).toContainText("<b>bold</b>");
    await page.screenshot({ path: test.info().outputPath("qa-gap-question-390.png"), fullPage: true });
  });

  test("a subtask row is two lines and moves only after ORDER", async ({ page, request }) => {
    test.setTimeout(60_000);
    for (let i = 1; i <= 30; i++) await createTaskAPI(request, projectId, `Step ${i}`, { parentTaskID: id });
    const order = async () => (await listSubtasksAPI(request, id)).map((t) => t.title);
    const start = await order();
    await page.goto(`/tasks/${id}`);
    await page.waitForTimeout(1000); // the parts that load after the page

    const rows = page.locator("#subtask-list li");
    await expect(rows).toHaveCount(30);
    for (const i of [0, 14, 29]) {
      const title = (await rows.nth(i).locator("a").boundingBox())!;
      const key = (await rows.nth(i).locator("span").first().boundingBox())!;
      const status = (await rows.nth(i).locator(".t-sub-r").boundingBox())!;
      expect(title.height, "the title is a 44px target").toBeGreaterThanOrEqual(44);
      expect(key.y, "the key is under the title").toBeGreaterThanOrEqual(title.y + title.height - 8);
      expect(Math.abs(key.y + key.height / 2 - status.y - status.height / 2), "key and status share a line").toBeLessThanOrEqual(3);
      expect((await rows.nth(i).boundingBox())!.height).toBeLessThanOrEqual(76);
      await expect(rows.nth(i).locator(".t-sub-act")).toBeHidden();
    }

    const toggle = page.getByRole("button", { name: "ORDER" });
    await toggle.tap();
    await expect(toggle).toHaveAttribute("aria-pressed", "true");
    const down = rows.first().getByRole("button", { name: /down$/ });
    const box = (await down.boundingBox())!;
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
    await down.tap();
    await expect(rows.first().locator("a")).toContainText(start[1]);
    expect((await order()).slice(0, 2)).toEqual([start[1], start[0]]);
    // The section was drawn again: the arrows stay for the next move.
    await expect(rows.first().locator(".t-sub-act")).toBeVisible();
    // The row that was second is first now and has only the arrow down.
    await rows.nth(1).getByRole("button", { name: /up$/ }).press("Enter");
    await expect(rows.first().locator("a")).toContainText(start[0]);
    await expect(rows.first().getByRole("button", { name: /down$/ })).toBeFocused();
    await toggle.tap();
    await expect(rows.first().locator(".t-sub-act")).toBeHidden();
    const dot = (await page.locator("#subtask-section .t-fresh-w").boundingBox())!;
    const head = (await toggle.boundingBox())!;
    expect(dot.y, "the dot is on the first line of the header").toBeLessThan(head.y + head.height);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });

  // Esc closes the innermost thing: a help sheet or an editor in the side
  // sheet first, the side sheet with the next press.
  for (const width of [390, 768]) {
    test(`Esc in the side sheet closes the help or the editor first, at ${width} px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/tasks/${id}`);
      const chip = page.locator("[data-sheet-toggle]:not(.t-sheet-q)");
      const sheet = page.locator("#task-sheet-wrap");
      await chip.click();
      await expect(sheet).toHaveAttribute("role", "dialog");

      const help = sheet.locator('[data-dialog-open="help-sched"]');
      await help.click();
      await expect(page.locator("#help-sched")).toBeVisible();
      await page.keyboard.press("Tab");
      await page.keyboard.press("Tab");
      expect(await page.evaluate(() => !document.activeElement!.closest("#task-sheet-wrap") || !!document.activeElement!.closest("#help-sched")), "Tab does not go behind the help").toBe(true);
      await page.keyboard.press("Escape");
      await expect(page.locator("#help-sched")).toBeHidden();
      await expect(sheet).toBeVisible();
      await expect(help).toBeFocused();

      await sheet.locator('[aria-label="Edit schedule"]').click();
      const due = sheet.locator("#gtd-panel input[name=dueAt]");
      await due.focus();
      await page.keyboard.press("Escape");
      await expect(due).toHaveCount(0);
      await expect(sheet).toBeVisible();
      await expect(sheet.locator('[aria-label="Edit schedule"]')).toBeFocused();

      await help.focus();
      await page.keyboard.press("Escape");
      await expect(sheet).toBeHidden();
      await expect(chip).toBeFocused();
    });
  }

  test("on a tablet the header keeps one line with ORDER and the add field", async ({ page, request }) => {
    await page.setViewportSize({ width: 768, height: 1024 });
    for (let i = 1; i <= 12; i++) await createTaskAPI(request, projectId, `Step ${i}`, { parentTaskID: id });
    await page.goto(`/tasks/${id}`);
    await page.waitForTimeout(1000);
    const order = (await page.getByRole("button", { name: "ORDER" }).boundingBox())!;
    const field = (await page.getByRole("textbox", { name: "New subtask title" }).boundingBox())!;
    expect(Math.min(order.width, order.height)).toBeGreaterThanOrEqual(44);
    expect(field.width).toBeGreaterThanOrEqual(120);
    expect(field.y, "one line").toBeLessThan(order.y + order.height);
    expect((await page.locator("#subtask-section > .t-h").boundingBox())!.height).toBeLessThanOrEqual(56);
  });

  test("the time of each change in History is on the screen", async ({ page, request }) => {
    await updateTaskAPI(request, id, { status: "in_progress" });
    await updateTaskAPI(request, id, { status: "review" });
    await page.goto(`/tasks/${id}`);
    await page.waitForTimeout(1000);
    await page.locator('[hx-get$="/tab/history"]').tap();
    const times = page.locator("#tab-content td", { hasText: /^\s*\d{4}-\d\d-\d\d \d\d:\d\d\s*$/ });
    await expect(times).toHaveCount(2);
    for (const time of await times.all()) {
      const box = (await time.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(390);
    }
    const inner = await page.locator("#tab-content table").evaluate((el) => [el.parentElement!.scrollWidth, el.parentElement!.clientWidth]);
    expect(inner[0], "the table does not scroll sideways").toBeLessThanOrEqual(inner[1]);
    await expect(page.getByRole("columnheader", { name: "Time" })).toHaveCount(1);
    await page.setViewportSize({ width: 1280, height: 800 });
    expect((await times.first().boundingBox())!.height, "the time is one line on a desktop").toBeLessThanOrEqual(50);
  });
});
