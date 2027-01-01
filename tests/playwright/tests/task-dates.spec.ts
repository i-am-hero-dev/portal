// covers: internal/task/views/task_dates* internal/task/views/task_form* internal/reminder/views internal/gtd/web
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, getTaskAPI, uniqueName } from "./helpers";

const REFUSAL = /defer date is after the due date.*defer 2027-06-01, due 2027-01-01/;

// expectRefused: the message is under the defer field, which has the focus, and
// everything typed is still there.
async function expectRefused(page: Page, form: string, typed: Record<string, string>): Promise<void> {
  const field = page.locator(`${form} [name="deferUntil"]`);
  await expect(page.locator(`${form} [name="deferUntil"] + .t-field-error`)).toHaveText(REFUSAL);
  await expect(field).toBeFocused();
  await expect(field).toHaveAccessibleDescription(REFUSAL);
  await expect(field).toHaveAttribute("aria-invalid", "true");
  for (const [name, value] of Object.entries(typed)) await expect(page.locator(`${form} [name="${name}"]`)).toHaveValue(value);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
}

for (const width of [390, 1280]) {
  test.describe(`Defer after due at ${width}px`, () => {
    test.use({ viewport: { width, height: 900 } });
    const typed = { deferUntil: "2027-06-01", deferReason: "needs a day of logs", dueAt: "2027-01-01" };
    let projectId = "";

    test.beforeAll(async ({ request }) => {
      await cleanupTestProjects(request);
    });
    test.beforeEach(async ({ request }) => {
      projectId = await createProjectAPI(request, uniqueName("Dates"));
    });
    test.afterEach(async ({ request }) => {
      await deleteProjectAPI(request, projectId);
    });

    test("Schedule refuses it at the field and keeps what was typed", async ({ page, request }) => {
      const { id } = await createTaskAPI(request, projectId, "DatesTask");
      await page.goto(`/tasks/${id}`);
      const form = 'form[hx-post$="/gtd/schedule"]';
      const edit = page.getByRole("button", { name: "Edit schedule" });
      if (width < 1280) await page.locator(".t-sheet-toggle:visible").first().click();
      await edit.click();
      for (const [name, value] of Object.entries(typed)) await page.locator(`${form} [name="${name}"]`).fill(value);
      await page.getByRole("button", { name: "Save dates" }).click();
      await expectRefused(page, form, typed);
      expect((await getTaskAPI(request, id)).deferUntil).toBeUndefined();

      // Sent again it is one message, not two; a good date is saved.
      await page.getByRole("button", { name: "Save dates" }).click();
      await expect(page.locator(".t-field-error")).toHaveCount(1);
      await page.locator(`${form} [name="deferUntil"]`).fill("2027-01-01");
      await page.getByRole("button", { name: "Save dates" }).click();
      await expect(page.locator(form)).toHaveCount(0);
      expect(String((await getTaskAPI(request, id)).deferUntil)).toContain("2027-01-01");
    });

    test("the new task form refuses it the same way", async ({ page }) => {
      await page.goto(`/tasks/new?projectID=${projectId}`);
      const form = 'form[hx-post="/tasks"]';
      const all = { ...typed, title: "Typed title" };
      for (const [name, value] of Object.entries(all)) await page.locator(`${form} [name="${name}"]`).fill(value);
      await page.getByRole("button", { name: "Create task" }).click();
      await expectRefused(page, form, all);
    });

    test("a message about the try before does not stay next to the new one", async ({ page, request }) => {
      const { id } = await createTaskAPI(request, projectId, "DatesTask");
      await page.goto(`/tasks/${id}`);
      const form = 'form[hx-post$="/gtd/schedule"]';
      if (width < 1280) await page.locator(".t-sheet-toggle:visible").first().click();
      await page.getByRole("button", { name: "Edit schedule" }).click();
      const save = page.getByRole("button", { name: "Save dates" });
      const alerts = page.locator("#gtd-panel [role=alert]");
      await page.locator(`${form} [name="deferReason"]`).fill(typed.deferReason);
      await save.click();
      await expect(alerts).toHaveText([/needs a defer date/]);
      await expect(page.locator(`${form} [name="deferReason"]`)).toBeFocused();
      // An impossible date is refused by the server, which draws the panel again.
      await page.locator(`${form} [name="dueAt"]`).evaluate((el: HTMLInputElement) => { el.type = "text"; el.value = "soon"; });
      await page.locator(`${form} [name="deferUntil"]`).fill(typed.deferUntil);
      await save.click();
      await expect(alerts).toHaveText([/invalid date/]);
      await page.locator(`${form} [name="dueAt"]`).fill(typed.dueAt);
      await save.click();
      await expect(alerts).toHaveText([REFUSAL]);
    });

    test("so does the inbox form", async ({ page, request }) => {
      const text = uniqueName("Thought");
      await page.goto("/inbox");
      await page.locator("#capture").fill(text);
      await page.getByRole("button", { name: "Add", exact: true }).click();
      const row = page.locator("li", { hasText: text });
      await row.locator('[hx-get$="/process"]').click();
      const form = 'form[hx-post$="/process"]';
      await page.locator(`${form} [name="projectID"]`).selectOption(projectId);
      const all = { ...typed, title: "Typed title" };
      for (const [name, value] of Object.entries(all)) await page.locator(`${form} [name="${name}"]`).fill(value);
      await page.getByRole("button", { name: "Create task" }).click();
      await expectRefused(page, form, { ...all, projectID: projectId });
    });
  });
}

// Nothing is written when a date passes, so no change is announced: the open
// lists follow the numbers of the sidebar all the same.
test.describe("A date that passes while the list is open", () => {
  let projectId = "";
  const soon = () => new Date(Date.now() + 9000).toISOString();
  // reads counts how often the page asks for its list again.
  const reads = (page: Page, path: string) => {
    const seen = { n: 0 };
    page.on("request", (r) => void (r.method() === "GET" && !r.isNavigationRequest() && new URL(r.url()).pathname === path && seen.n++));
    return seen;
  };

  test.beforeEach(async ({ request }) => {
    await cleanupTestProjects(request);
    projectId = await createProjectAPI(request, uniqueName("Passing"));
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("a deferred task comes to next actions", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "Comes back");
    await callToolAPI(request, "update_task", { task_key: key, defer_until: soon() });
    await page.goto(`/next?project=${projectId}`);
    await expect(page.locator(`#row-${id}`)).toHaveCount(0);
    await expect(page.locator(`#row-${id}`)).toHaveCount(1, { timeout: 20_000 });
  });

  test("a task gets overdue, and the list is read once", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "Is due");
    await callToolAPI(request, "update_task", { task_key: key, due_at: soon() });
    await page.goto("/overdue");
    await page.waitForTimeout(3000); // the pushes about the new task are over
    await expect(page.locator(`#row-${id}`)).toHaveCount(0);
    const list = reads(page, "/overdue");
    await expect(page.locator(`#row-${id}`)).toHaveCount(1, { timeout: 20_000 });
    await page.waitForTimeout(2000);
    expect(list.n).toBe(1);
  });

  // The first numbers of a late stream know the date already, the list does not.
  test("a date that passes before the live stream opens", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "Is due early");
    const due = Date.now() + 5000;
    await callToolAPI(request, "update_task", { task_key: key, due_at: new Date(due).toISOString() });
    await page.route("**/events/stream?*", async (route) => {
      await new Promise((go) => setTimeout(go, Math.max(0, due + 3000 - Date.now())));
      await route.continue();
    });
    await page.goto("/overdue");
    const list = reads(page, "/overdue");
    await expect(page.locator(`#row-${id}`)).toHaveCount(0);
    expect(Date.now(), "the page was read before the date").toBeLessThan(due);
    await expect(page.locator(`#row-${id}`)).toHaveCount(1, { timeout: 20_000 });
    await page.waitForTimeout(2000);
    expect(list.n).toBe(1);
  });

  test("a hold ends on /review, and To check shows the task", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "Is measured");
    for (const status of ["in_progress", "review"]) await callToolAPI(request, "update_task", { task_key: key, status });
    await callToolAPI(request, "update_task", { task_key: key, status: "hold", hold_kind: "prod_window", hold_until: soon(), reason: "a short look" });
    await page.goto("/review");
    await expect(page.locator(`#row-${id}`)).toHaveCount(0);
    await expect(page.locator(`#row-${id}`)).toHaveCount(1, { timeout: 30_000 });
  });
});
