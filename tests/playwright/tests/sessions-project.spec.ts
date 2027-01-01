// covers: internal/agentevent/views/all_sessions* internal/agentevent/views/board* internal/agentevent/views/session_forms* internal/agentevent/views/session_detail*
import type { APIRequestContext, Locator } from "@playwright/test";
import { expect, test } from "./user";
import { randomUUID } from "crypto";
import { createProjectAPI, deleteProjectAPI, uniqueName } from "./helpers";

// A session is known from its hook events; this sends one as the hook does.
async function hookEvent(request: APIRequestContext, id: string, cwd: string, name: string, event = "UserPromptSubmit") {
  const resp = await request.post("/api/v1/agent-events", {
    headers: { "X-Machine": "laptop" },
    data: {
      session_id: id,
      hook_event_name: event,
      cwd,
      _iamhero: { git_remote: "", git_branch: "", start_dir: cwd, repo_root: "", session_name: name },
    },
  });
  expect(resp.ok(), await resp.text()).toBeTruthy();
}

async function open(row: Locator) {
  await row.locator("summary").first().click();
  await expect(row.locator(".t-sdet-in")).toBeVisible();
}

test.describe("The project of a session", () => {
  let projectId: string;
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Sess"));
  });
  test.afterEach(async ({ request }) => deleteProjectAPI(request, projectId));

  test("sessions of one name show their ids, and the name keeps its room", async ({ page, request }) => {
    const name = `Refactor the delivery record of pull requests ${randomUUID().slice(0, 6)}`;
    const ids = [0, 1].map(() => `codex-01999f2a-1111-7000-8000-${randomUUID().slice(-12)}`);
    for (const id of ids) await hookEvent(request, id, `/work/${randomUUID()}`, name);
    // One of them waits for the owner, so its line has chips too.
    await request.post("/api/v1/agent-events", { headers: { "X-Machine": "laptop" }, data: { session_id: ids[1], hook_event_name: "PermissionRequest", tool_name: "Bash", cwd: "/work" } });
    for (const width of [390, 768, 1024, 1300, 1900]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/sessions");
      for (const id of ids) {
        const cell = page.locator(`#sess-${id} .t-sl-name`);
        await expect(cell.getByText(`codex …${id.slice(-8)}`, { exact: true })).toBeVisible();
        const [text, spill] = await cell.evaluate((e) => [e.querySelector("b")!.getBoundingClientRect().width, e.scrollWidth - e.clientWidth]);
        expect(text, `the name at ${width}px`).toBeGreaterThan(90);
        expect(spill, `the line at ${width}px`).toBeLessThanOrEqual(0);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    }
  });

  test("a folder is added to a project from the row, for later sessions too", async ({ page, request }) => {
    const dir = `/work/${randomUUID()}`;
    const [first, later] = [randomUUID(), randomUUID()];
    await hookEvent(request, first, `${dir}/app`, "first session");
    await page.goto("/sessions");
    const row = page.locator(`#sess-${first}`);
    await open(row);
    await expect(row.getByText("no project", { exact: true })).toBeVisible();

    await row.getByText("add this folder to a project").click();
    await expect(row.getByText(`Sessions in ${dir}/app and below, now and later`)).toBeVisible();
    // An open form is not taken away by a refresh of the list.
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("sessions-sent")));
    await page.waitForTimeout(1000);
    await expect(row.getByRole("combobox")).toBeVisible();

    await row.getByRole("combobox").selectOption(projectId);
    await row.getByRole("button", { name: "Add" }).click();
    // The answer is in the same row and has the focus, since its form is gone.
    await expect(row.locator("#sproj-done")).toContainText(`Sessions in ${dir}/app and below now count as`);
    await expect(row.locator("#sproj-done")).toBeFocused();
    await expect(row.locator(`a[href="/projects/${projectId}"]`).first()).toBeVisible();
    await expect(row.getByText("no project", { exact: true })).toHaveCount(0);

    await hookEvent(request, later, `${dir}/app/cmd`, "later session");
    await page.reload();
    await open(page.locator(`#sess-${later}`));
    await expect(page.locator(`#sess-${later} a[href="/projects/${projectId}"]`)).toBeVisible();
  });

  test("the first session appears on an open project page", async ({ page, request }) => {
    const dir = `/work/${randomUUID()}`;
    const first = randomUUID();
    const poll = async () => {
      const answer = page.waitForResponse((r) => r.url().endsWith(`/projects/${projectId}/agent-sessions`));
      await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("poll-30s")));
      expect((await answer).ok()).toBeTruthy();
    };
    await page.setViewportSize({ width: 1300, height: 500 });
    await page.goto(`/projects/${projectId}`);
    const panel = page.locator("#agent-sessions");
    await expect(panel).toHaveAttribute("hidden", "");
    await poll(); // an empty answer keeps asking too
    await expect(panel).toBeHidden();

    // The folder becomes one of the project on another page.
    const other = await page.context().newPage();
    await hookEvent(request, first, dir, "the first one");
    await other.goto("/sessions");
    const row = other.locator(`#sess-${first}`);
    await open(row);
    await row.getByText("add this folder to a project").click();
    await row.getByRole("combobox").selectOption(projectId);
    await row.getByRole("button", { name: "Add" }).click();
    await expect(row.locator("#sproj-done")).toBeVisible();
    await other.close();

    // The panel comes above a field that somebody types in: it stays in place.
    const field = page.locator("#route-pattern");
    await field.click();
    await field.pressSequentially("half a path");
    const top = () => field.evaluate((e) => Math.round(e.getBoundingClientRect().top));
    const before = await top();
    await page.evaluate(() => ((window as unknown as { here: boolean }).here = true));
    await poll();
    await expect(panel.getByText("the first one")).toBeVisible();
    expect(await page.evaluate(() => (window as unknown as { here?: boolean }).here), "no navigation").toBe(true);
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("half a path");
    expect(Math.abs((await top()) - before), "the field moved").toBeLessThanOrEqual(2);
  });

  test("another open form keeps its choice, and Escape closes one", async ({ page, request }) => {
    const [a, b] = [randomUUID(), randomUUID()];
    await hookEvent(request, a, `/work/${a}`, "session a");
    await hookEvent(request, b, `/work/${b}`, "session b");
    await page.goto("/sessions");
    const [rowA, rowB] = [a, b].map((id) => page.locator(`#sess-${id}`)) as [Locator, Locator];
    for (const row of [rowA, rowB]) {
      await open(row);
      await row.getByText("add this folder to a project").click();
      await row.getByRole("combobox").selectOption(projectId);
    }
    await rowA.getByRole("button", { name: "Add" }).click();
    await expect(rowA.locator("#sproj-done")).toBeVisible();
    await expect(rowB.getByRole("combobox")).toHaveValue(projectId);
    await rowB.getByRole("combobox").press("Escape");
    await expect(rowB.getByRole("combobox")).toBeHidden();
    await expect(rowB.locator("summary", { hasText: "add this folder" })).toBeFocused();
    // The dropped choice does not hold the list back: a new session appears.
    const c = randomUUID();
    await hookEvent(request, c, `/work/${c}`, "session c");
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("sessions-sent")));
    await expect(page.locator(`#sess-${c}`)).toBeVisible();
  });

  test("says why a folder cannot be added", async ({ page, request }) => {
    const [wide, ok] = [randomUUID(), randomUUID()];
    await hookEvent(request, wide, "/tmp", "top folder");
    await hookEvent(request, ok, `/work/${ok}`, "a session");
    await page.goto("/sessions");
    const wideRow = page.locator(`#sess-${wide}`);
    await open(wideRow);
    await expect(wideRow.getByText("its folder /tmp is too wide to add to a project")).toBeVisible();
    await expect(wideRow.getByRole("combobox")).toHaveCount(0);

    const row = page.locator(`#sess-${ok}`);
    await open(row);
    await row.getByText("add this folder to a project").click();
    await row.getByRole("combobox").selectOption(projectId);
    await deleteProjectAPI(request, projectId);
    await row.getByRole("button", { name: "Add" }).click();
    await expect(row.locator(".t-form-error")).toContainText("not found");
  });

  test("a session that reported no folder says so and how to fix it", async ({ page, request }) => {
    const id = randomUUID();
    await hookEvent(request, id, "", "no folder yet");
    await page.goto("/sessions");
    const row = page.locator(`#sess-${id}`);
    await open(row);
    await expect(row.getByText("no project", { exact: true })).toHaveAttribute("title", /has not reported its folder/);
    await expect(row.getByText("this session has not reported its folder")).toBeVisible();
    await expect(row.getByText("add this folder to a project")).toHaveCount(0);

    const how = row.getByRole("button", { name: /how to fix/ });
    const sheet = page.getByRole("dialog", { name: "A session without a folder" });
    await how.click();
    await expect(sheet).toBeVisible();
    // A refresh of the list does not close the sheet under the reader.
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("sessions-sent")));
    await page.waitForTimeout(1000);
    await expect(sheet).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
    await expect(how).toBeFocused();

    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    await how.click();
    expect((await sheet.boundingBox())!.width).toBeLessThanOrEqual(390);
    await page.keyboard.press("Escape");

    // The next event with a folder ends it.
    await hookEvent(request, id, `/work/${id}`, "no folder yet");
    await page.reload();
    await expect(row.getByText("add this folder to a project")).toBeVisible();
    await expect(how).toHaveCount(0);
  });

  test("a session known only by its channel says that its computer is unknown too", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const id = randomUUID();
    const poll = await request.get(`/api/v1/agent-messages?session_id=${id}&via=channel`);
    expect(poll.ok(), await poll.text()).toBeTruthy();
    await page.goto("/sessions");
    const row = page.locator(`#sess-${id}`);
    await open(row);
    await expect(row.getByText("this session has reported neither its folder nor its computer")).toBeVisible();
    // The way to ask it is open, and a tap just above the field is not taken by the button.
    await expect(row.getByRole("button", { name: "Send" })).toBeEnabled();
    const how = row.getByRole("button", { name: /how to fix/ });
    await how.scrollIntoViewIfNeeded();
    const taken = await how.evaluate((b) => {
      const r = b.getBoundingClientRect();
      return document.elementFromPoint(r.x + r.width / 2, r.bottom + 6) === b;
    });
    expect(taken).toBe(false);
  });

  test("on a phone an idle row shows its name and its project", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const renamed = await request.put(`/api/projects/${projectId}`, { data: { name: "A project with a very long name that no phone shows on one line" } });
    expect(renamed.ok(), await renamed.text()).toBeTruthy();
    const id = randomUUID();
    await hookEvent(request, id, `/work/${id}`, "a long name of a session that ended");
    await hookEvent(request, id, `/work/${id}`, "a long name of a session that ended", "SessionEnd");
    await page.goto("/sessions");
    await page.locator("#sessions-idle-btn").click();
    const row = page.locator(`#sess-${id}`);
    await expect(row.getByText("no project", { exact: true })).toBeVisible();
    expect((await row.locator(".t-sl-name > b").boundingBox())!.width).toBeGreaterThan(200);
    await open(row);
    await row.getByText("add this folder to a project").click();
    await row.getByRole("combobox").selectOption(projectId);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "the open form fits").toBe(390);
    await row.getByRole("button", { name: "Add" }).click();
    await expect(row.locator("#sproj-done")).toBeInViewport();
    await expect(row.locator(".t-sl-name").getByText("no project")).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    await page.screenshot({ path: test.info().outputPath("phone.png"), fullPage: true });

    await row.getByRole("link", { name: "Change in Repos & routing" }).click();
    await expect(page.locator("#routes-h")).toBeInViewport();
  });
});
