// covers: internal/gtd/web internal/tasksearch/views internal/project/views/areas* internal/task/views/task_form* internal/task/views/questions* static/js/app.js internal/apps/assets/layouts internal/apps/assets/css
import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "./user";
import { askQuestionAPI, callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, expectPushKeepsCursor, getTaskAPI, uniqueName } from "./helpers";

// The list pages of the sidebar and the pages beside them: typing in their
// fields survives a push, and they follow what an agent changes.

async function emptyInbox(request: APIRequestContext): Promise<void> {
  const left = await (await request.get("/api/v1/inbox")).json();
  for (const it of left.data ?? []) await request.delete(`/api/v1/inbox/${it.id}`);
}
const addThought = async (request: APIRequestContext, content: string) =>
  expect((await request.post("/api/v1/inbox", { data: { content } })).ok()).toBeTruthy();

test.describe("List pages", () => {
  let projectId: string;
  let task: { id: string; key: string };

  test.beforeEach(async ({ request }) => {
    await cleanupTestProjects(request);
    await emptyInbox(request);
    projectId = await createProjectAPI(request, uniqueName("Lst"));
    task = await createTaskAPI(request, projectId, "The task");
  });
  test.afterEach(async ({ request }) => {
    await emptyInbox(request);
    await deleteProjectAPI(request, projectId);
  });

  test("typing in the filter of every list survives a push", async ({ page }) => {
    test.setTimeout(120_000);
    for (const view of ["today", "next", "flagged", "overdue", "forecast", "completed", "someday", "all", "questions"]) {
      await expectPushKeepsCursor(page, `/${view}`, ["#f-q"]);
    }
    await expectPushKeepsCursor(page, `/next?project=${projectId}`, ["#perspective-name"]);
  });

  test("typing in the inbox survives a push", async ({ page, request }) => {
    test.setTimeout(60_000);
    await addThought(request, "buy screws");
    await expectPushKeepsCursor(page, "/inbox", ["#capture"]);
    await expectPushKeepsCursor(page, "/inbox", ['#inbox-live textarea[name="content"]'], {
      open: (p) => p.getByRole("button", { name: "Edit inbox item" }).click(),
    });
    await expectPushKeepsCursor(page, "/inbox", ['#inbox-live [name="title"]', '#inbox-live [name="projectID"]', '#inbox-live [name="tags"]'], {
      open: (p) => p.getByRole("button", { name: "Make task" }).click(),
    });
    // A refresh puts a new button in place of the one with the focus.
    await expectPushKeepsCursor(page, "/inbox", ['[id^="inbox-make-"]', '[id^="inbox-edit-"]', '[id^="inbox-discard-"]'], { replaced: true });
  });

  test("typing in the editors of the other pages survives a push", async ({ page, request }) => {
    test.setTimeout(120_000);
    await callToolAPI(request, "update_task", { task_key: task.key, status: "someday" });
    await expectPushKeepsCursor(page, "/review", ['.t-row-decide:not([hidden]) input[name="reason"]'], {
      open: (p) => p.getByRole("button", { name: `Drop ${task.key}` }).click(),
    });
    await expectPushKeepsCursor(page, `/t/${task.key}/scenarios`, ['#scen-split textarea[name="text"]'], {
      open: (p) => p.getByText("+ SCENARIO", { exact: true }).click(),
    });
    await expectPushKeepsCursor(page, "/settings/tenants", ["#tenant-name"]);
    await expectPushKeepsCursor(page, "/search?q=task", ["#search-page-q"]);
    await expectPushKeepsCursor(page, `/tasks/new?projectID=${projectId}`, ["#title", "#description", "#deferReason"], { start: "#title", still: true });
    await expectPushKeepsCursor(page, `/tasks/${task.id}/edit`, ["#title", "#description", "#priority"], { start: "#title", still: true });
    await expectPushKeepsCursor(page, "/projects/new", ["#name", "#description"], { still: true });
  });

  test("typing in the settings, the areas and the dialogs survives a push", async ({ page, request }) => {
    test.setTimeout(180_000);
    await callToolAPI(request, "update_project", { project_key: task.key.split("-")[0], area: "Workshop" });
    await expectPushKeepsCursor(page, "/areas", ['#areas-panel input[name="to"]']);
    await expectPushKeepsCursor(page, "/areas", ['[id="area-ok-Workshop"]'], { replaced: true });
    await expectPushKeepsCursor(page, "/profile", ["#displayName", "#bio"]);
    await expectPushKeepsCursor(page, "/settings/tokens", ["#token-name"]);
    for (const field of ["#df-checks", "#df-rules"]) {
      await expectPushKeepsCursor(page, "/settings/runners", [field], {
        // The field sits in a folded part; the person opens it by its line.
        open: (p) => p.locator("details", { has: p.locator(field) }).last().locator("> summary").click(),
      });
    }
    await expectPushKeepsCursor(page, "/settings/webhooks", ["#hk-name"]);
    for (const field of ["#search-q", "#feedback-text"]) {
      await expectPushKeepsCursor(page, "/today", [field], {
        open: (p) => p.locator(field).evaluate((el) => el.closest("dialog")!.showModal()),
      });
    }
  });

  test("typing the description of a context survives a push", async ({ page, request }) => {
    const name = uniqueName("ctx").toLowerCase();
    await callToolAPI(request, "create_context", { name, description: "Things to do at the hardware store" });
    await callToolAPI(request, "set_tag", { task_key: task.key, key: name });
    try {
      await expectPushKeepsCursor(page, "/contexts", [`[id^="ctx-"][id*="${name}"] textarea, details[open] textarea[name="description"]`], {
        open: (p) => p.getByLabel(`Edit context ${name}`).click(),
      });
    } finally {
      // A context outlives its project, and the next run may not make one with the
      // same words. One that is still on a task cannot be deleted.
      await callToolAPI(request, "remove_tag", { task_key: task.key, key: name });
      const gone = await request.post("/contexts/delete", { form: { name } });
      expect(gone.ok(), await gone.text()).toBeTruthy();
    }
  });

  test("the questions list follows a new question", async ({ page, request }) => {
    await page.goto("/questions");
    await page.waitForTimeout(1000); // the live stream is open
    const row = page.locator("main").getByText(task.key);
    await expect(row).toHaveCount(0);
    await askQuestionAPI(request, task.key, "Which screws?");
    await expect(row.first()).toBeVisible({ timeout: 15_000 });
  });

  test("the areas follow an agent, and wait for a name that is being typed", async ({ page, request }) => {
    const project = task.key.split("-")[0];
    const setArea = (area: string) => callToolAPI(request, "update_project", { project_key: project, area });
    await setArea("");
    await page.goto("/areas");
    await page.waitForTimeout(1000); // the live stream is open
    const count = page.locator("#areas-count");
    await expect(count).toHaveText("0");
    await setArea("Workshop");
    const field = page.locator('[id="area-Workshop"]');
    await expect(field).toBeVisible();
    await expect(count).toHaveText("1");

    await field.fill("Gara");
    await setArea("Office");
    await page.waitForTimeout(2000);
    await expect(field).toHaveValue("Gara");
    await expect(field).toBeFocused();
    await field.press("Escape");
    await expect(field).toHaveValue("Workshop");
    await field.blur();
    await expect(page.locator('[id="area-Office"]')).toBeVisible();
    await expect(field).toHaveCount(0);

    // What a rename did stays on the page after the refresh that follows it, and
    // the button that has the focus does not hold the next one.
    await page.locator('[id="area-Office"]').fill("Garage");
    await page.locator('[id="area-ok-Office"]').press("Enter");
    const said = page.locator("#areas-panel [role=status]");
    await expect(said).toHaveText("1 project moved to Garage");
    await expect(page.locator('[id="area-ok-Garage"]')).toBeFocused();
    await setArea("Home");
    await expect(page.locator('[id="area-Home"]')).toBeVisible();
    await expect(page.locator("#areas-h"), "the focused row is gone").toBeFocused();
    await expect(said).toBeVisible();

    // A project that comes with an area, and one that goes away.
    const name = uniqueName("Two");
    await callToolAPI(request, "create_project", { name, area: "Cellar" });
    const cellar = page.locator('[id="area-Cellar"]');
    await expect(cellar).toBeVisible();
    await expect(count).toHaveText("2");
    const list = await (await request.get("/api/projects")).json();
    await deleteProjectAPI(request, (list.data ?? list).find((p: { name: string }) => p.name === name).id);
    await expect(cellar).toHaveCount(0);
  });

  test("a results page stays a list when a task gets the searched key", async ({ page, request }) => {
    const [project, number] = task.key.split("-");
    const next = `${project}-${Number(number) + 1}`;
    await page.goto(`/search?q=${next}`);
    await page.waitForTimeout(1000); // the live stream is open
    const made = await createTaskAPI(request, projectId, "The next one");
    expect(made.key).toBe(next);
    await expect(page.locator("#search-page-results li", { hasText: next })).toBeVisible({ timeout: 10_000 });
    await expect(page).toHaveURL(new RegExp(`/search\\?q=${next}$`));
  });

  test("a rename of an area shows on another open page", async ({ page, context, request }) => {
    await callToolAPI(request, "update_project", { project_key: task.key.split("-")[0], area: "Workshop" });
    const other = await context.newPage();
    await other.goto("/areas");
    await other.waitForTimeout(1000); // the live stream is open
    await page.goto("/areas");
    await page.locator('[id="area-Workshop"]').fill("Garage");
    await page.locator('[id="area-ok-Workshop"]').press("Enter");
    await expect(other.locator('[id="area-Garage"]')).toBeVisible();
  });

  test("the search results follow the tasks, and the field keeps what is typed", async ({ page, request }) => {
    await page.goto("/search?q=screwdriver");
    await page.waitForTimeout(1000); // the live stream is open
    const results = page.locator("#search-page-results");
    await expect(results).toContainText("No task matches");
    await page.locator("#search-page-q").fill("screwdriver and more");
    const made = await createTaskAPI(request, projectId, "Buy a screwdriver");
    const row = results.locator("li", { hasText: made.key });
    await expect(row).toContainText("todo", { timeout: 10_000 });
    await callToolAPI(request, "update_task", { task_key: made.key, status: "cancelled", reason: "Not needed." });
    await expect(row).toContainText("cancelled", { timeout: 10_000 });
    await expect(page.locator("#search-page-q")).toHaveValue("screwdriver and more");
    await expect(page.locator("#search-page-q")).toBeFocused();

    // A result with the focus stays under it; the list goes on once it is left.
    await row.getByRole("link").focus();
    await callToolAPI(request, "update_task", { task_key: made.key, title: "Buy two screwdrivers" });
    await page.waitForTimeout(4000);
    await expect(row.getByRole("link")).toBeFocused();
    await page.locator("#search-page-q").focus();
    await expect(row).toContainText("two screwdrivers", { timeout: 10_000 });
  });

  test("the inbox follows what an agent adds and takes away", async ({ page, request }) => {
    await page.goto("/inbox");
    await expect(page.locator("#inbox-empty")).toBeVisible();
    await page.waitForTimeout(1000); // the live stream is open
    await page.locator("#capture").fill("half a thought");
    await addThought(request, "from an agent");
    const row = page.locator("#inbox-list li", { hasText: "from an agent" });
    await expect(row).toBeVisible();
    await expect(page.locator("#inbox-count")).toHaveText("1");
    await expect(page.locator("#inbox-empty")).toHaveCount(0);
    await expect(page.locator("#capture")).toHaveValue("half a thought");
    await emptyInbox(request);
    await expect(row).toHaveCount(0);
    await expect(page.locator("#inbox-count")).toHaveText("0");
    await expect(page.locator("#inbox-empty")).toBeVisible();
  });

  test("the inbox count is true after every action, and the new task is named", async ({ page }) => {
    page.on("dialog", (dialog) => dialog.accept());
    await page.goto("/inbox");
    const count = page.locator("#inbox-count");
    for (const [n, text] of [[1, "first"], [2, "second"]] as const) {
      await page.locator("#capture").fill(text);
      await page.getByRole("button", { name: "Add", exact: true }).click();
      await expect(count).toHaveText(String(n));
    }
    await expect(page.locator("#inbox-list li")).toHaveCount(2);

    const first = page.locator("#inbox-list li", { hasText: "first" });
    await first.getByRole("button", { name: "Make task" }).click();
    await page.locator('#inbox-live [name="projectID"]').selectOption(projectId);
    await page.locator('#inbox-live [name="title"]').press("Enter");
    const said = page.locator("#inbox-said");
    await expect(said).toContainText(/created .+ first/);
    await expect(said).toBeFocused();
    await expect(count).toHaveText("1");

    await page.getByRole("button", { name: "Discard inbox item" }).click();
    await expect(count).toHaveText("0");
    await expect(page.locator("#inbox-empty")).toBeVisible();
    await expect(said, "a refresh leaves the line").toContainText("created");
    await said.getByRole("link").click();
    await expect(page).toHaveURL(/\/tasks\/[0-9a-f]{24}$/);
  });

  test("an open form of the inbox: the count goes on, the dot keeps the text, and it closes when the item is gone", async ({ page, request }) => {
    await addThought(request, "stays open");
    await addThought(request, "goes away");
    await page.goto("/inbox");
    await page.waitForTimeout(1000); // the live stream is open
    await page.locator("#inbox-list li", { hasText: "stays open" }).getByRole("button", { name: "Edit inbox item" }).click();
    const text = page.locator('#inbox-live textarea[name="content"]');
    await text.fill("half typed");
    await page.locator("#inbox-list li", { hasText: "goes away" }).getByRole("button", { name: "Discard inbox item" }).press("Enter");
    await expect(page.locator("#inbox-count")).toHaveText("1");
    await page.locator("#fresh-btn-inbox").click();
    await page.waitForTimeout(500);
    await expect(text).toHaveValue("half typed");
    await emptyInbox(request);
    await expect(page.locator("#inbox-count")).toHaveText("0");
    await page.locator("#inbox-live form").getByRole("button", { name: "Cancel" }).click();
    await expect(page.locator("#inbox-list li")).toHaveCount(0);
    await expect(page.locator("#inbox-empty")).toBeVisible();
    await expect(page.locator(".t-form-error")).toHaveCount(0);
  });

  test("a refresh of the inbox that failed says so until the next one works", async ({ page, request }) => {
    await page.goto("/inbox");
    await page.waitForTimeout(1000); // the live stream is open
    await page.route("**/inbox", (route) => route.fulfill({ status: 500, body: "" }), { times: 1 });
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("gtd-changed")));
    const failed = page.locator("#inbox-live .t-form-error");
    await expect(failed).toContainText("Couldn't refresh the inbox");
    await addThought(request, "after the failure");
    await expect(page.locator("#inbox-list li")).toHaveCount(1);
    await expect(failed).toHaveCount(0);
  });

  test("the task edit page keeps what an agent wrote meanwhile", async ({ page, request }) => {
    await page.goto(`/tasks/${task.id}/edit`);
    await callToolAPI(request, "update_task", { task_key: task.key, description: "Written by an agent", priority: "high" });
    await page.locator("#title").fill("A new title");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page).toHaveURL(new RegExp(`/tasks/${task.id}$`));
    expect(await getTaskAPI(request, task.id)).toMatchObject({ title: "A new title", description: "Written by an agent", priority: "high" });

    // The same field changed by both: refused, and the typed text stays.
    await page.goto(`/tasks/${task.id}/edit`);
    await callToolAPI(request, "update_task", { task_key: task.key, description: "Written again" });
    await page.locator("#description").fill("Mine");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page.getByText("the description changed since you opened this form")).toBeVisible();
    await expect(page.locator("#description")).toHaveValue("Mine");
    expect(await getTaskAPI(request, task.id)).toMatchObject({ description: "Written again" });
  });

  test("a phone: no sideways scroll, and fields do not make the page zoom", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await addThought(request, `https://example.com/${"long".repeat(40)}`);
    await page.goto("/inbox");
    await page.getByRole("button", { name: "Make task" }).click();
    await page.locator('#inbox-live [name="projectID"]').selectOption(projectId);
    await page.getByRole("button", { name: "Create task" }).click();
    await expect(page.locator("#inbox-said")).toContainText("created");
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "a long address as the title").toBe(390);
    for (const [url, field] of [[`/next?project=${projectId}`, "#f-q"], [`/all?project=${projectId}`, "#f-q"], [`/tasks/${task.id}/edit`, "#description"]]) {
      await page.goto(url);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), url).toBe(390);
      expect(await page.locator(field).evaluate((el) => parseFloat(getComputedStyle(el).fontSize)), url).toBeGreaterThanOrEqual(16);
    }
  });
});
