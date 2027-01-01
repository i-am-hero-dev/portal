// covers: internal/task/views/hold* internal/task/views/held* internal/gtd/web
import { expect, test } from "./user";
import { callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, inTheme, uniqueName } from "./helpers";

// The project page lists the tasks on hold as a group of their own, each with its reason.
test.describe("Tasks on hold", () => {
  let projectId = "";
  const tasks: Record<string, { id: string; key: string }> = {};

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Hold"));
    for (const title of ["Is ready", "Has a question", "Depends on the ready one", "Waits for a deploy", "Is measured"]) {
      tasks[title] = await createTaskAPI(request, projectId, title);
    }
    const set = (title: string, args: object) => callToolAPI(request, "update_task", { task_key: tasks[title].key, ...args });
    await callToolAPI(request, "ask_owner", {
      task_key: tasks["Has a question"].key,
      questions: [{ text: "Which colour?", why: "It is seen.", recommended: "Green.", tried: "Nothing to look up.", owner_hands: "The answer.", kind: "access" }],
    });
    await set("Depends on the ready one", { depends_on: [tasks["Is ready"].key] });
    await set("Waits for a deploy", { status: "hold", hold_kind: "deploy", hold_ref: "a1b2c3d4" });
    await set("Is measured", {
      status: "hold", hold_kind: "prod_window", hold_until: "2099-01-01",
      reason: "a day of the access log with https://logs.example.com/a/very/long/address/that/does/not/break/anywhere",
    });
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  for (const width of [390, 1440]) {
    test(`are a group on the project page with their reasons at ${width}px`, async ({ page }, info) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/projects/${projectId}`);
      const card = page.locator("#project-held");
      await expect(card.getByRole("heading", { name: "On hold", exact: true })).toBeVisible();
      const row = (title: string) => card.locator("li", { hasText: title });
      await expect(card.locator("li")).toHaveCount(4);
      await expect(row("Has a question")).toContainText("waits for the owner's answer to Q1");
      await expect(row("Depends on the ready one")).toContainText(`waits for ${tasks["Is ready"].key}`);
      await expect(row("Waits for a deploy")).toContainText("waits for the deploy of a1b2c3d4");
      await expect(row("Is measured")).toContainText("until 2099-01-01 00:00 UTC · then back to todo");
      await expect(row("Is measured").locator(".t-defer-until")).toHaveText("hold");
      await expect(row("Is ready")).toHaveCount(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      await card.scrollIntoViewIfNeeded();
      await info.attach(`held-${width}`, { body: await page.screenshot(), contentType: "image/png" });
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/held-${width}.png` });
    });
  }

  test("are not among the next actions, nor in their count", async ({ page, request }) => {
    await page.goto(`/next?project=${projectId}`);
    const rows = page.locator('main [id^="row-"]');
    await expect(rows).toHaveCount(1);
    await expect(rows).toContainText("Is ready");
    await expect(page.locator("main")).toContainText("blocked 4");
    const count = async () => Number((await page.locator('nav a[href="/next"], aside a[href="/next"]').first().innerText()).match(/\d+\s*$/)?.[0]);
    const before = await count();
    await page.waitForTimeout(1000); // the page's stream is open

    await callToolAPI(request, "update_task", { task_key: tasks["Waits for a deploy"].key, lift_hold: "it is live" });
    await expect(rows).toHaveCount(2, { timeout: 10_000 });
    await expect.poll(count, { timeout: 10_000 }).toBe(before + 1);
  });

  test("leave the open card when the hold is lifted, and the line is in the activity", async ({ page, request }) => {
    await page.goto(`/projects/${projectId}`);
    const card = page.locator("#project-held");
    await expect(card.locator("li")).toHaveCount(4);
    await page.waitForTimeout(1000); // the page's stream is open
    const { id, key } = tasks["Depends on the ready one"];
    await callToolAPI(request, "update_task", { task_key: key, lift_hold: "reads the old file instead" });
    await expect(card.locator("li")).toHaveCount(3, { timeout: 10_000 });

    await page.goto(`/tasks/${id}`);
    await expect(page.locator("body")).toContainText("lifted the hold: reads the old file instead");
    await expect(page.locator("#task-head .t-hold")).toHaveCount(0);
  });

  // A task in review that is measured until a date reads "hold".
  for (const width of [390, 1440]) {
    test(`in review read hold on the task page at ${width}px, and are not to check`, async ({ page, request }, info) => {
      const { id, key } = tasks["Is measured"];
      await page.setViewportSize({ width, height: 900 });
      const badge = page.locator('[data-count-key="review"]').first();
      const count = async () => Number(((await badge.textContent()) ?? "").trim() || 0);
      await page.goto("/review");
      const before = await count();
      for (const status of ["in_progress", "review"]) await callToolAPI(request, "update_task", { task_key: key, status });
      await page.goto("/review");
      await expect(page.locator(`#row-${id}`), "nothing to check yet").toHaveCount(0);
      await expect.poll(count).toBe(before);

      // The all-tasks list: the status column says hold, in its own colour.
      await page.goto(`/all?project=${projectId}`);
      const cell = (row: string) => page.locator(`#row-${row} .c-st`);
      await expect(cell(id)).toHaveText("hold");
      const ring = (row: string) => cell(row).locator(".t-dot").evaluate((dot) => getComputedStyle(dot).boxShadow);
      expect(await ring(id)).toContain("inset");
      expect(await ring(tasks["Is ready"].id)).toBe("none");
      for (const scheme of ["light", "dark"] as const) {
        await info.attach(`all-${width}-${scheme}`, { body: await inTheme(page, scheme, () => page.screenshot()), contentType: "image/png" });
      }

      await page.goto(`/tasks/${id}`);
      const status = page.locator("button#task-status");
      await expect(status).toContainText(/hold\s*· waits for a day of the access log/);
      await expect(status).toContainText("until 2099-01-01 00:00 UTC");
      await expect(status).toContainText("then back to review");
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      for (const scheme of ["light", "dark"] as const) {
        await info.attach(`status-${width}-${scheme}`, { body: await inTheme(page, scheme, () => page.screenshot()), contentType: "image/png" });
      }
      await page.getByRole("button", { name: "Help: the status" }).click();
      const help = page.locator("dialog[open]");
      await expect(help).toContainText("then back to review");
      await info.attach(`status-help-${width}`, { body: await page.screenshot(), contentType: "image/png" });
      await page.keyboard.press("Escape");

      // The editor offers the workflow status; leaving it shows the hold again.
      await status.click();
      await expect(page.locator("#task-status select option").first()).toHaveText("Review");
      await page.keyboard.press("Escape");
      await expect(status).toContainText("then back to review");

      await page.waitForTimeout(1000); // the page's stream is open
      await callToolAPI(request, "update_task", { task_key: key, lift_hold: "measured enough" });
      await expect(status, "the open page follows").toHaveText(/review$/);
      await expect(status).not.toContainText("hold");
      await page.goto("/review");
      await expect(page.locator(`#row-${id}`)).toHaveCount(1);
      await expect.poll(count).toBe(before + 1);
    });
  }

  // A hold can be filtered and searched for.
  for (const width of [390, 1440]) {
    test(`are found by their status at ${width}px`, async ({ page, request }, info) => {
      await page.setViewportSize({ width, height: 900 });
      const rows = page.locator('main [id^="row-"]');
      const chips = page.getByRole("group", { name: "Filter by status" });
      const shot = async (name: string) => {
        for (const scheme of ["light", "dark"] as const) {
          await info.attach(`${name}-${width}-${scheme}`, { body: await inTheme(page, scheme, () => page.screenshot()), contentType: "image/png" });
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      };

      await page.goto(`/all?project=${projectId}`);
      await expect(rows).toHaveCount(5);
      await expect(chips.getByRole("link")).toHaveText(["any", "todo 1", "hold 4"]);
      await shot("chips");
      await chips.getByRole("link", { name: "hold 4" }).click();
      await expect(rows).toHaveCount(4);
      await expect(page).toHaveURL(/status=hold/);
      await expect(chips.locator('[aria-current="true"]')).toHaveText("hold 4");
      await chips.getByRole("link", { name: "todo 1" }).click();
      await expect(rows).toHaveCount(1);

      await page.goto(`/all?project=${projectId}&q=${encodeURIComponent("status:hold deploy")}`);
      await expect(rows).toHaveCount(1);
      await expect(rows).toContainText("Waits for a deploy");

      const badge = page.locator('[data-count-key="hold"]').first();
      const count = async () => Number(((await badge.textContent()) ?? "").trim() || 0);
      await page.goto(`/hold?project=${projectId}`);
      await expect(page.getByRole("heading", { level: 1 })).toContainText(/on hold/i);
      await expect(rows).toHaveCount(4);
      await expect.poll(count).toBeGreaterThanOrEqual(4);
      await shot("hold-page");
      const before = await count();
      await page.waitForTimeout(1000); // the page's stream is open
      await callToolAPI(request, "update_task", { task_key: tasks["Is measured"].key, lift_hold: "measured enough" });
      await expect(rows).toHaveCount(3, { timeout: 10_000 });
      await expect.poll(count, { timeout: 10_000 }).toBe(before - 1);

      await page.goto(`/search?q=${encodeURIComponent("status:hold")}`);
      await expect(page.locator("main")).toContainText(tasks["Waits for a deploy"].key);
      await expect(page.locator("main")).not.toContainText(tasks["Is ready"].key);
      await shot("search");
    });
  }

  test("end by themselves when their date comes", async ({ page, request }) => {
    const { id, key } = tasks["Is ready"];
    const until = new Date(Date.now() + 8000).toISOString();
    await callToolAPI(request, "update_task", { task_key: key, status: "hold", hold_kind: "prod_window", hold_until: until, reason: "a short look" });
    await page.goto(`/hold?project=${projectId}`);
    await expect(page.locator(`#row-${id}`)).toHaveCount(1);
    await expect(page.locator(`#row-${id}`), "the open list follows").toHaveCount(0, { timeout: 30_000 });
  });

  test("read hold among the possible parents of a task", async ({ page }) => {
    await page.goto(`/tasks/${tasks["Is ready"].id}`);
    await page.locator("#task-parent").getByRole("button", { name: /change/i }).click();
    const choice = (title: string) => page.locator("#parent-results li", { hasText: title });
    await expect(choice("Is measured")).toContainText(/hold$/);
    await expect(choice("Waits for a deploy")).toContainText(/hold$/);
  });

  test("a hold for another task ends on the open page when that task closes", async ({ page, request }) => {
    const { id } = tasks["Depends on the ready one"];
    await page.goto(`/tasks/${id}`);
    const status = page.locator("button#task-status");
    await expect(status).toContainText(`waits for ${tasks["Is ready"].key}`);
    await page.waitForTimeout(1000); // the page's stream is open
    await callToolAPI(request, "update_task", { task_key: tasks["Is ready"].key, status: "cancelled", reason: "not needed" });
    await expect(status).toHaveText(/todo$/, { timeout: 10_000 });
  });

  test("say on the task page and in the lists what they wait for", async ({ page, request }) => {
    const { id } = tasks["Waits for a deploy"];
    await page.goto(`/tasks/${id}`);
    const status = page.locator("button#task-status");
    await expect(status).toHaveText(/hold\s*· waits for the deploy of a1b2c3d4\s*· then back to todo$/);
    await page.waitForTimeout(1000); // the page's stream is open
    const { key } = tasks["Waits for a deploy"];
    await callToolAPI(request, "update_task", { task_key: key, status: "hold", hold_kind: "other", reason: "the new part" });
    await expect(status, "the open page follows").toContainText("waits for the new part");
    await page.goto(`/all?project=${projectId}`);
    await expect(page.locator(`#row-${id} .t-hold`)).toHaveText("on hold: the new part");
    await expect(page.locator(`#row-${id} .c-st`)).toHaveText("hold");
    await expect(page.locator(`#row-${tasks["Depends on the ready one"].id} .c-st`)).toHaveText("hold");
    await expect(page.locator(`#row-${tasks["Is ready"].id} .c-st`)).toHaveText("todo");
    await expect(page.locator(`#row-${tasks["Depends on the ready one"].id} .t-hold`)).toHaveCount(0);
    await expect(page.locator(`#row-${tasks["Depends on the ready one"].id} .t-block`)).toHaveCount(1);
  });
});
