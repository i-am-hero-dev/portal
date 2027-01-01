// covers: internal/project/views internal/spend/views internal/task/views/deferred*
import type { Locator, Page } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, deleteProjectAPI, sendHookAPI, uniqueName, uploadUsageAPI } from "./helpers";

test.describe("Projects (authenticated)", () => {
  test("project list page loads", async ({ page }) => {
    await page.goto("/projects");
    await expect(page).not.toHaveURL(/\/login/);
    await expect(page.locator("body")).toContainText(/projects|no projects/i);
  });

  test("project list API returns 200", async ({ request }) => {
    const resp = await request.get("/projects");
    expect(resp.ok()).toBeTruthy();
  });

  test("new project form loads", async ({ page }) => {
    await page.goto("/projects/new");
    await expect(page).not.toHaveURL(/\/login/);
    await expect(page.locator('form[hx-post="/projects"]')).toBeVisible();
  });

  test("create project via API and view detail", async ({
    page,
    request,
  }) => {
    const name = `Create-${Date.now()}`;
    const projectId = await createProjectAPI(request, name);

    await page.goto(`/projects/${projectId}`);
    await expect(page.locator("body")).toContainText(name);

    await deleteProjectAPI(request, projectId);
  });

  test("edit project updates name", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, `Edit-${Date.now()}`);

    await page.goto(`/projects/${projectId}/edit`);
    await expect(page).not.toHaveURL(/\/login/);

    const nameInput = page.locator('input[name="name"]');
    await expect(nameInput).toBeVisible();
    const newName = `Edited-${Date.now()}`;
    await nameInput.fill(newName);

    // PUT via HTMX — use API to verify instead of relying on HX-Redirect
    const resp = await request.put(`/api/projects/${projectId}`, {
      data: { name: newName },
    });
    expect(resp.ok()).toBeTruthy();

    // Verify on detail page
    await page.goto(`/projects/${projectId}`);
    await expect(page.locator("body")).toContainText(newName);

    await deleteProjectAPI(request, projectId);
  });

  test("delete project removes it from list", async ({ page, request }) => {
    const name = `Delete-${Date.now()}`;
    const projectId = await createProjectAPI(request, name);

    // Verify it appears in the list
    await page.goto("/projects");
    await expect(page.locator("body")).toContainText(name);

    // Delete via API
    await deleteProjectAPI(request, projectId);

    // Verify it's gone
    await page.goto("/projects");
    await expect(page.locator("body")).not.toContainText(name);
  });

  test("deleting a project takes its tasks off every list", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Leave"));
    const keys: string[] = [];
    for (const title of ["To be checked", "Maybe one day", "Next thing"]) keys.push((await createTaskAPI(request, projectId, title)).key);
    const [review, someday, todo] = keys;
    await callToolAPI(request, "update_task", { task_key: review, status: "in_progress" });
    await callToolAPI(request, "update_task", { task_key: review, status: "review" });
    await callToolAPI(request, "update_task", { task_key: someday, status: "someday" });
    const main = page.locator("main");
    await page.goto("/review");
    for (const key of [review, someday]) await expect(main).toContainText(key);
    await page.goto("/all");
    await expect(main).toContainText(todo);

    await page.goto(`/projects/${projectId}`);
    page.once("dialog", (d) => d.accept());
    const deleted = page.waitForResponse((r) => r.request().method() === "DELETE" && r.ok());
    await page.getByRole("button", { name: "DELETE", exact: true }).click();
    await deleted;
    await page.waitForURL("**/projects"); // the page goes there by itself
    for (const path of ["/review", "/all", "/next"]) {
      await page.goto(path);
      await expect(main).toBeVisible();
      for (const key of keys) await expect(main, `${key} on ${path}`).not.toContainText(key);
    }
    expect((await request.get(`/t/${review}`)).status()).toBe(404);
  });

  test("deleted project not in list", async ({ request }) => {
    const name = `Gone-${Date.now()}`;
    const projectId = await createProjectAPI(request, name);
    await deleteProjectAPI(request, projectId);

    // Soft-deleted project should not appear in the project list
    const resp = await request.get("/api/projects");
    expect(resp.ok()).toBeTruthy();
    const body = await resp.json();
    const projects = body.data ?? body ?? [];
    const found = Array.isArray(projects)
      ? projects.some((p: { name?: string }) => p.name === name)
      : false;
    expect(found).toBe(false);
  });
});

// A card with "delay:" in its trigger asks some seconds after a push. An answer
// that replaces the card in that time must not take the waiting push with it.
test.describe("A push while a delayed card loads", () => {
  // slowDown lets the answers of a path be read at once and come late.
  async function slowDown(page: Page, path: string, ms: number): Promise<() => number> {
    let asked = 0;
    await page.route(`**${path}`, async (route) => {
      asked++;
      const response = await route.fetch();
      await new Promise((done) => setTimeout(done, ms));
      await route.fulfill({ response });
    });
    return () => asked;
  }

  test("the Deferred card shows a task that was deferred meanwhile", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Late"));
    const first = await createTaskAPI(request, projectId, "Deferred first");
    const second = await createTaskAPI(request, projectId, "Deferred second");
    await page.goto(`/projects/${projectId}`);
    const card = page.locator("#project-deferred");
    await expect(card).toHaveAttribute("hx-trigger", /delay:2s/);
    await page.waitForTimeout(3500); // the pushes of the new tasks are over
    const asked = await slowDown(page, `/projects/${projectId}/deferred`, 2000);

    await callToolAPI(request, "update_task", { task_key: first.key, defer_until: "2099-01-01" });
    await expect.poll(asked, { timeout: 10_000 }).toBe(1);
    await callToolAPI(request, "update_task", { task_key: second.key, defer_until: "2099-01-02" });
    await expect(card).toContainText("Deferred first"); // the first answer, read before the second change
    await expect(card).not.toContainText("Deferred second");
    await expect(card).toContainText("Deferred second", { timeout: 10_000 });
    await page.waitForTimeout(4000);
    expect(asked(), "one more request, not a loop").toBe(2);
    await deleteProjectAPI(request, projectId);
  });

  // The answer may be read before a change whose push comes right after the request left.
  for (const [when, trigger] of [["a refresh", "fresh-refresh"], ["the first load", "load"]]) {
    test(`a push in the first moments of ${when} is asked for once more`, async ({ page, request }) => {
      const projectId = await createProjectAPI(request, uniqueName("Early"));
      const { key } = await createTaskAPI(request, projectId, "Deferred task");
      await callToolAPI(request, "update_task", { task_key: key, defer_until: "2099-01-01" });
      await new Promise((done) => setTimeout(done, 3500)); // the pushes so far are over
      // Two pushes, 5 ms after the first request of the card that this trigger sends.
      await page.addInitScript((trigger) => {
        const seen = ((window as any).asked = [] as number[]);
        document.addEventListener("htmx:beforeSend", (e) => {
          const { elt, triggeringEvent } = (e as CustomEvent).detail.requestConfig;
          if (elt.id !== "project-deferred") return;
          if (!seen.length && trigger !== "load" && triggeringEvent?.type !== trigger) return; // "load" is the first one
          seen.push(performance.now());
          if (seen.length > 1) return;
          setTimeout(() => {
            for (let i = 0; i < 2; i++) (window as any).htmx.trigger(document.body, "gtd-changed");
          }, 5);
        });
      }, trigger);
      // The answer comes before the delay of the card (2 s) is over, but after the pushes.
      await page.route(`**/projects/${projectId}/deferred`, async (route) => {
        const response = await route.fetch();
        await new Promise((done) => setTimeout(done, 300));
        await route.fulfill({ response });
      });
      await page.goto(`/projects/${projectId}`);
      const card = page.locator("#project-deferred");
      await expect(card).toContainText("Deferred task");
      if (trigger !== "load") await card.evaluate((elt, name) => (window as any).htmx.trigger(elt, name), trigger);
      const asked = () => page.evaluate(() => (window as any).asked.length);
      await expect.poll(asked, { timeout: 6000 }).toBe(2);
      await page.waitForTimeout(3500);
      expect(await asked(), "one repeat for both pushes").toBe(2);
      await deleteProjectAPI(request, projectId);
    });
  }

  test("the current week of the spend card counts a task that was done meanwhile", async ({ page, request }) => {
    test.setTimeout(90_000);
    const projectId = await createProjectAPI(request, uniqueName("Late"));
    const tasks = [];
    for (const title of ["Done first", "Done second", "Done third"]) tasks.push(await createTaskAPI(request, projectId, title));
    for (const status of ["in_progress", "review"]) for (const { key } of tasks) await callToolAPI(request, "update_task", { task_key: key, status });
    const done = (key: string) => callToolAPI(request, "update_task", { task_key: key, status: "done" });
    await done(tasks[0].key);
    await page.goto(`/projects/${projectId}`);
    const week = page.locator('#project-spend tbody[hx-trigger*="delay:10s"]');
    const count = week.locator("td").first();
    await expect(count).toHaveText("1");
    await page.waitForTimeout(12_500); // the pushes so far are over
    const asked = await slowDown(page, new URL((await week.getAttribute("hx-get"))!, page.url()).pathname, 3000);

    await done(tasks[1].key);
    await expect.poll(asked, { timeout: 20_000 }).toBe(1);
    await done(tasks[2].key);
    await expect(count).toHaveText("2");
    await expect(count).toHaveText("3", { timeout: 20_000 });
    expect(asked(), "one more request").toBe(2);
    await deleteProjectAPI(request, projectId);
  });
});

// The tooltip of every bar stays inside the plot, at 390 px and on a desktop,
// also with the longest text a bar can have.
async function expectTipsInsidePlot(page: Page, card: Locator) {
  const before = page.viewportSize()!;
  const bars = card.locator(".t-spend-bar");
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    for (let i = 0; i < (await bars.count()); i++) {
      await bars.nth(i).hover();
      const tip = bars.nth(i).locator(".t-spend-tip");
      // Set at every bar: a refresh of the card brings the real text back.
      await tip.evaluate((t) => (t.textContent = "Wed 23 Dec, 23:00 – 24:00: $12,529.85 and 113.2M tokens without a price"));
      await expect(tip).toBeVisible();
      const [t, bar, plot] = await Promise.all([tip, bars.nth(i), card.locator(".t-spend-bars")].map((l) => l.boundingBox()));
      const at = `bar ${i} at ${width} px`;
      expect(t!.x, at).toBeGreaterThanOrEqual(plot!.x - 1);
      expect(t!.x + t!.width, at).toBeLessThanOrEqual(plot!.x + plot!.width + 1);
      expect(t!.x, `${at}: over its bar`).toBeLessThanOrEqual(bar!.x + 1);
      expect(t!.x + t!.width, `${at}: over its bar`).toBeGreaterThanOrEqual(bar!.x + bar!.width - 1);
    }
  }
  await page.setViewportSize(before);
}

// From the hook of an agent to the page: the waiter sums the hours once a
// minute, so the first look at a number may take that long.
test.describe("Spend chart of a project", () => {
  test.use({ timezoneId: "Asia/Tokyo" });

  test("shows what a session spent on its task, by day and by hour", async ({ page, request }) => {
    test.setTimeout(180_000);
    const projectId = await createProjectAPI(request, uniqueName("Spend"));
    const { key } = await createTaskAPI(request, projectId, "Count the money");
    const card = page.locator("#project-spend-chart");
    await page.goto(`/projects/${projectId}`);
    await expect(card).toContainText("no agent work in 30 days");

    const session_id = "5b0c8a52-0000-4000-8000-000000000804";
    await sendHookAPI(request, { session_id, hook_event_name: "SessionStart", cwd: "/work/acme" });
    await sendHookAPI(request, { session_id, hook_event_name: "PostToolUse", tool_name: "mcp__iamhero__claim_task", tool_input: { task_key: key }, tool_response: {} });
    // $20 for a million tokens of Opus; the other model has no price.
    await uploadUsageAPI(request, session_id, [
      { model: "claude-opus-5-6", out: 150_000 },
      { model: "gpt-unknown", out: 2_000_000 },
    ]);
    // Nobody touches the page: the push of the waiter brings the number.
    await expect(card).toContainText("$3.00", { timeout: 120_000 });

    const today = new Intl.DateTimeFormat("en-GB", { weekday: "short", timeZone: "Asia/Tokyo" }).format(new Date());
    const bars = card.locator(".t-spend-bar");
    await expect(bars).toHaveCount(30);
    await expect(bars.last()).toHaveAttribute("aria-pressed", "true");
    await expect(bars.last()).toHaveAttribute("aria-label", new RegExp(`^${today} .*: \\$3\\.00 and 2\\.0M tokens without a price$`));
    await expect(card.getByRole("link", { name: key })).toHaveAttribute("href", `/t/${key}`);

    await expectTipsInsidePlot(page, card);

    // Another day, by a click and from the keyboard; the focus stays.
    await bars.nth(10).click();
    await expect(bars.nth(10)).toHaveAttribute("aria-pressed", "true");
    await expect(card).toContainText("no agent work");
    await card.getByRole("button", { name: "Later", exact: true }).press("Enter");
    await expect(bars.nth(11)).toHaveAttribute("aria-pressed", "true");
    await expect(card.getByRole("button", { name: "Later", exact: true })).toBeFocused();
    // The arrow keys go from the bar that is chosen, and the new day is said.
    await bars.nth(11).press("ArrowRight");
    await expect(bars.nth(12)).toHaveAttribute("aria-pressed", "true");
    await expect(bars.nth(12)).toBeFocused();
    await expect(page.locator("#project-spend-said")).toContainText("$0 no agent work");
    await bars.nth(12).press("ArrowLeft");
    await expect(bars.nth(11)).toBeFocused();
    // A refresh keeps the chosen day.
    await Promise.all([page.waitForResponse(/spend-chart/), card.getByRole("button", { name: "Refresh this card" }).click()]);
    await expect(bars.nth(11)).toHaveAttribute("aria-pressed", "true");

    // The last bar: Later has nowhere to go and keeps the focus.
    await bars.nth(28).click();
    await expect(bars.nth(28)).toHaveAttribute("aria-pressed", "true");
    await card.getByRole("button", { name: "Later", exact: true }).press("Enter");
    await expect(bars.last()).toHaveAttribute("aria-pressed", "true");
    await expect(card.getByRole("button", { name: "Later", exact: true })).toBeFocused();
    await expect(card.getByRole("button", { name: "Later", exact: true })).toHaveAttribute("aria-disabled", "true");
    await card.getByRole("button", { name: "open hours" }).press("Enter");
    await expect(card.getByRole("heading", { name: new RegExp(`^Spend · ${today}`) })).toBeVisible();
    await expect(bars).toHaveCount(24);
    await expect(card.getByRole("button", { name: "Later", exact: true })).toBeFocused();
    await expect(card.locator('.t-spend-bar[aria-pressed="true"]')).toHaveAttribute("aria-label", /\$3\.00/);

    await card.getByRole("button", { name: "48 hours" }).click();
    await expect(bars).toHaveCount(48);
    await expectTipsInsidePlot(page, card);
    await card.getByRole("button", { name: "Help: the numbers of the chart" }).click();
    const help = page.getByRole("dialog", { name: "Spend by day and hour" });
    await expect(help).toBeVisible();
    await expect(help).toContainText("A task cannot move to another project");
    await deleteProjectAPI(request, projectId);
  });
});
