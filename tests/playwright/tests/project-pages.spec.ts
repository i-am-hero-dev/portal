// covers: internal/project/views internal/room/views internal/github internal/tenants/views internal/agentevent/views/routes* internal/wal/views internal/runsecret/views internal/orchestrator/views/settings*
import { randomUUID } from "crypto";
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, deleteProjectAPI, expectPushKeepsCursor, sendHookAPI, uniqueName } from "./helpers";

// The project page, its settings and the projects list.
test.describe("Project pages", () => {
  let id = "";
  let key = "";

  test.beforeEach(async ({ request }) => {
    id = await createProjectAPI(request, uniqueName("Page"));
    key = (await createTaskAPI(request, id, "First task")).key.replace(/-\d+$/, "");
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, id);
  });

  for (const [name, path, fields] of [
    ["project page", "", ["#agent-routes [name=kind]", "#agent-routes [name=pattern]", "#agent-routes [name=label]", "#room-text"]],
    ["WAL filter", "/wal", ["#wal-task", "#wal-q", "#wal-kind"]],
  ] as [string, string, string[]][]) {
    test(`${name}: typing survives every push`, async ({ page }) => {
      test.setTimeout(60_000 + 10_000 * fields.length);
      await expectPushKeepsCursor(page, `/projects/${id}${path}`, fields);
    });
  }

  // These pages have no part that a push refreshes, so a real change is made.
  for (const [path, field] of [
    ["/edit", "#description"],
    ["/goals?edit=1", "#prd"],
    ["/settings/workflow", "#wf-new"],
    ["/settings/watchdog", "#stuck-after"],
    ["/settings/orchestrator", "#orch-goal"],
    ["/settings/security-scan", "#scan-days"],
    ["/settings/secrets", "#rs-name"],
  ]) {
    test(`${path}: typing survives a change of the project`, async ({ page, request }) => {
      await page.goto(`/projects/${id}${path}`);
      await page.waitForTimeout(1000); // the live stream is open
      await expect(page.locator("body")).toBeFocused();
      const control = page.locator(field);
      await control.click();
      await control.pressSequentially("12");
      const value = await control.inputValue();
      await callToolAPI(request, "update_project", { project_key: key, overview: "Changed meanwhile." });
      await callToolAPI(request, "update_task", { task_key: `${key}-1`, title: "Changed too" });
      await page.waitForTimeout(2000);
      await expect(control).toBeFocused();
      await expect(control).toHaveValue(value);
    });
  }

  test("saving the edit form keeps what an agent wrote meanwhile", async ({ page, request }) => {
    await page.goto(`/projects/${id}/edit`);
    await callToolAPI(request, "update_project", { project_key: key, overview: "Written by an agent." });
    await page.locator("#area").fill("Робота над теплицею та ставком у саду");
    await page.getByRole("button", { name: "Save" }).click();
    await page.waitForURL(`**/projects/${id}`);
    await expect(page.locator("main")).toContainText("Written by an agent.");
    await expect(page.locator("main")).toContainText("Робота над теплицею");
  });

  test("a text that both changed is refused and stays in the form", async ({ page, request }) => {
    await page.goto(`/projects/${id}/edit`);
    await callToolAPI(request, "update_project", { project_key: key, overview: "Written by an agent." });
    await page.locator("#overview").fill("Written by the owner.");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page.locator("main .t-form-error")).toContainText("the overview changed since you opened this form");
    await expect(page.locator("#overview")).toHaveValue("Written by the owner.");
  });

  test("the workflow form keeps the focus and says what is saved", async ({ page }) => {
    await page.goto(`/projects/${id}/settings/workflow`);
    const field = page.locator("#wf-new");
    const state = page.locator("#wf-state");
    const error = page.locator("#workflow-form .t-form-error");
    await field.fill("Blocked 1!");
    await field.press("Enter");
    await expect(error).toContainText("must start with a letter");
    await expect(field).toHaveValue("Blocked 1!");
    await expect(field).toBeFocused();

    await field.fill("review");
    await field.press("Enter");
    await expect(error).toContainText("already has this status");

    await field.fill("blocked");
    await field.press("Enter");
    await expect(error).toHaveCount(0);
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("");
    await expect(state).toHaveText("not saved yet");

    page.on("dialog", (d) => d.accept());
    await page.getByRole("button", { name: "Remove status Review" }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("button", { name: "Remove status Done" })).toBeFocused();

    await page.getByRole("button", { name: "Save workflow" }).click();
    await expect(state).toHaveText("Saved");
    await page.reload();
    await expect(page.getByRole("button", { name: "Remove status Blocked" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Remove status Review" })).toHaveCount(0);
  });

  test("a workflow is saved beside cancelled and someday tasks, but keeps a status that a subtask has", async ({ page, request }) => {
    const cancelled = await createTaskAPI(request, id, "Not needed");
    await callToolAPI(request, "update_task", { task_key: cancelled.key, status: "cancelled", reason: "not needed" });
    const someday = await createTaskAPI(request, id, "Maybe later");
    await callToolAPI(request, "update_task", { task_key: someday.key, status: "someday" });
    const parent = await createTaskAPI(request, id, "Parent");
    const child = await createTaskAPI(request, id, "Child", { parentTaskID: parent.id });
    await callToolAPI(request, "update_task", { task_key: child.key, status: "in_progress" });

    await page.goto(`/projects/${id}/settings/workflow`);
    const move = page.locator('#workflow-form input[type=checkbox]:not(:checked)').first();
    const name = await move.getAttribute("name");
    await move.check();
    await page.getByRole("button", { name: "Save workflow" }).click();
    await expect(page.locator("#wf-state")).toHaveText("Saved");
    await page.reload();
    await expect(page.locator(`#workflow-form [name="${name}"]`)).toBeChecked();

    page.on("dialog", (d) => d.accept());
    await page.getByRole("button", { name: "Remove status In Progress" }).click();
    await page.getByRole("button", { name: "Save workflow" }).click();
    await expect(page.locator("#workflow-form .t-form-error")).toContainText("in_progress (1 task)");
    await page.reload();
    await expect(page.getByRole("button", { name: "Remove status In Progress" })).toBeVisible();
  });

  test("the focus stays in the form after a repo is added and an area is renamed", async ({ page, request }) => {
    await page.goto(`/projects/${id}`);
    const pattern = page.locator("#route-pattern");
    await pattern.fill("github.com/acme/portal");
    await pattern.press("Enter");
    await expect(page.locator("#agent-routes .t-routes-list")).toContainText("github.com/acme/portal");
    await expect(pattern).toBeFocused();

    await callToolAPI(request, "update_project", { project_key: key, area: "Work" });
    await page.goto("/areas");
    await page.locator('[id="area-Work"]').fill("Office");
    await page.keyboard.press("Enter");
    await expect(page.locator('[id="area-Office"]')).toBeFocused();
    await page.locator('[id="area-Office"]').fill("Work");
    await page.locator('[id="area-ok-Office"]').press("Enter");
    await expect(page.locator('[id="area-ok-Work"]')).toBeFocused();
  });

  test("long names fit a phone", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await callToolAPI(request, "update_project", {
      project_key: key,
      area: "Very long area name of sixty letters that fills the field up",
      description: "A long first line that says what the project is for and goes on for quite a while. ".repeat(3),
    });
    await callToolAPI(request, "add_repo", { project_key: key, remote: `github.com/acme/${"long-name-".repeat(7)}end`, label: "frontend" });
    for (const path of ["/projects", `/projects/${id}`]) {
      await page.goto(path);
      await page.waitForTimeout(1000);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBe(390);
    }
  });

  test("three members with long names stay in three lines and open to full names", async ({ page, request }) => {
    const dir = `/work/${id}`;
    const made = await request.post(`/projects/${id}/agent-routes`, { form: { kind: "cwd_prefix", pattern: dir, label: "" } });
    expect(made.ok()).toBeTruthy();
    for (let n = 1; n <= 3; n++) {
      const name = `Session number ${n} with a long name that says what it works on`;
      await sendHookAPI(request, { session_id: randomUUID(), cwd: dir, hook_event_name: "UserPromptSubmit", prompt: "go", _iamhero: { session_name: name, start_dir: dir } });
    }
    for (const [width, colorScheme] of [[1440, "light"], [390, "dark"], [390, "light"]] as const) {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme });
      await page.goto(`/projects/${id}`);
      const row = page.locator("#room-members-btn");
      await expect(page.locator(".t-room-member:visible")).toHaveCount(3);
      expect((await row.boundingBox())!.height, `member row at ${width}`).toBeLessThanOrEqual(80);
      await row.getByText("full names").click();
      const cut = () => page.locator(".t-room-member").evaluateAll((all) => all.filter((el) => el.scrollWidth > el.clientWidth && getComputedStyle(el).overflow === "hidden").length);
      await expect.poll(cut, "every name shows in full").toBe(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });

  test("many sessions: each has its name, the room's members stay in three lines", async ({ page, request }) => {
    test.setTimeout(60_000);
    const dir = `/work/${id}`;
    const made = await request.post(`/projects/${id}/agent-routes`, { form: { kind: "cwd_prefix", pattern: dir, label: "" } });
    expect(made.ok()).toBeTruthy();
    const name = (n: number) => `Session number ${n} with a long name that says what it works on`;
    for (let n = 1; n <= 11; n++) {
      const base = { session_id: randomUUID(), cwd: dir, _iamhero: { session_name: name(n), start_dir: dir } };
      await sendHookAPI(request, { ...base, hook_event_name: "UserPromptSubmit", prompt: "go" });
      if (n > 1) await sendHookAPI(request, { ...base, hook_event_name: "Stop" });
    }
    for (const [width, colorScheme] of [[1440, "light"], [390, "dark"]] as const) {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme });
      await page.goto(`/projects/${id}`);
      const rows = page.locator("#agent-sessions .t-asess");
      await expect(rows).toHaveCount(11);
      await expect(rows.filter({ hasText: name(7) })).toHaveCount(1);
      await expect(page.locator("#agent-sessions").getByText("active (estimated)")).toHaveCount(1);
      await expect(rows.filter({ hasText: "active (estimated)" })).toContainText(name(1));

      const row = page.locator("#room-members-btn");
      const members = page.locator(".t-room-member:visible");
      await expect(members).toHaveCount(3);
      expect((await row.boundingBox())!.height, `member row at ${width}`).toBeLessThanOrEqual(80);
      await row.focus();
      await page.keyboard.press("Enter");
      await expect(members).toHaveCount(11);
      // A refresh keeps the list open and the focus on it.
      await callToolAPI(request, "room_post", { room: key, text: `hello at ${width}` });
      await expect(page.locator("#room-live")).toContainText(`hello at ${width}`);
      await expect(members).toHaveCount(11);
      await expect(row).toBeFocused();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });

  test("the page and the list follow what an agent changes", async ({ page, context, request }) => {
    const list = await context.newPage();
    await list.goto("/projects");
    await page.goto(`/projects/${id}`);
    await expect(page.locator("#agent-routes[hx-trigger]")).toBeVisible();
    await page.waitForTimeout(1000); // both live streams are open
    const named = uniqueName("Renamed");
    await callToolAPI(request, "update_project", { project_key: key, name: named, overview: "Written while the page is open." });
    const card = page.locator("#project-card");
    await expect(card).toContainText("Written while the page is open.", { timeout: 4000 });
    await expect(card.getByRole("heading", { level: 1 })).toHaveText(named);
    await expect(list.locator(`#prj-${id}`)).toContainText(named, { timeout: 4000 });

    await callToolAPI(request, "add_repo", { project_key: key, remote: "github.com/acme/portal", label: "" });
    const row = page.locator("#agent-routes li", { hasText: "github.com/acme/portal" });
    await expect(row).toContainText("PENDING", { timeout: 4000 });
    await expect(row.getByRole("button", { name: "Confirm rule" })).toBeVisible();

    // What the press did stays said after the push that follows it.
    await row.getByRole("button", { name: "Confirm rule" }).click();
    await expect(page.locator("#routes-said")).toContainText("repo confirmed");
    await page.waitForTimeout(2000);
    await expect(row).not.toContainText("PENDING");
    await expect(page.locator("#routes-said")).toContainText("repo confirmed");

    // Links in the refreshed parts still open whole pages.
    await list.locator(`#prj-open-${id}`).click();
    await expect(list.locator("#project-card")).toBeVisible();
    await list.locator("#prj-goals").click();
    await expect(list).toHaveURL(new RegExp(`/projects/${id}/goals$`));
    await expect(list.locator("main h1")).toHaveCount(1);
  });

  test("a proposal waits while the owner types a repo, and then shows", async ({ page, request }) => {
    await page.goto(`/projects/${id}`);
    const field = page.locator("#route-pattern");
    await field.click();
    await field.pressSequentially("github.com/acme/mine");
    await page.waitForTimeout(1000);
    const top = () => field.evaluate((el) => Math.round(el.getBoundingClientRect().top));
    const before = await top();
    await callToolAPI(request, "add_repo", { project_key: key, remote: "github.com/acme/portal", label: "" });
    await callToolAPI(request, "update_project", { project_key: key, overview: "A new line above the field.\n\nAnd one more." });
    await expect(page.locator("#project-card")).toContainText("And one more.", { timeout: 4000 });
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("github.com/acme/mine");
    expect(Math.abs((await top()) - before), "the field stays where it was").toBeLessThanOrEqual(2);

    await field.fill("");
    await field.blur();
    await expect(page.locator("#agent-routes")).toContainText("github.com/acme/portal", { timeout: 4000 });
  });
});
