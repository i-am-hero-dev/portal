// covers: internal/task/views/scenario_page* internal/task/views/comment_form*
import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, deleteProjectAPI, uniqueName } from "./helpers";

const refused = "reload the page and judge again";

test.describe("A verdict on what the page shows", () => {
  let projectId = "";
  let key = "";

  const answer = (request: APIRequestContext, result: string) =>
    callToolAPI(request, "report_progress", {
      task_key: key,
      summary: "Read again",
      scenarios: [{ id: "S1", result, evidence_kind: "reasoning", evidence: "I read the table", note: "read" }],
    });

  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Verdict"));
    ({ key } = await createTaskAPI(request, projectId, "JudgedTask"));
    await callToolAPI(request, "update_task", { task_key: key, scenarios: [{ text: "@manual\nScenario: the numbers\n  Then they are right" }] });
    await answer(request, "pass");
    await callToolAPI(request, "update_task", { task_key: key, status: "in_progress" });
    await callToolAPI(request, "update_task", { task_key: key, status: "review" });
  });

  test.afterEach(async ({ request }) => deleteProjectAPI(request, projectId));

  test("is refused, the form says why and keeps the note", async ({ page, request }) => {
    await page.goto(`/t/${key}/scenarios`);
    const form = page.locator("#scen-S1 .t-scen-judge");
    await form.locator('input[name="note"]').fill("looks right");
    await answer(request, "fail");
    await page.waitForTimeout(2500); // the push came, and the page waits with it
    await form.locator('button[value="accepted"]').click();
    await expect(form.locator(".t-form-error")).toContainText(refused);
    await expect(form.locator('input[name="note"]')).toHaveValue("looks right");

    await page.reload();
    await form.locator('button[value="rejected"]').click();
    await expect(page.locator("#scen-S1")).toContainText("rejected");
  });

  test("is refused after the scenario was edited", async ({ page, request }) => {
    await page.goto(`/t/${key}/scenarios`);
    const form = page.locator("#scen-S1 .t-scen-judge");
    await form.locator('input[name="note"]').fill("looks right");
    const other = await page.context().newPage(); // the owner edits it in another tab
    await other.goto(`/t/${key}/scenarios?s=S1&tab=spec`);
    await other.locator('.t-sheet textarea[name="text"]').fill("@manual\nScenario: the numbers\n  Then they are right to the cent");
    await other.locator('.t-sheet form button[type="submit"]').first().click();
    await expect(other.locator("#scen-S1 .t-sp-spec")).toContainText("to the cent");
    await form.locator('button[value="accepted"]').click();
    await expect(form.locator(".t-form-error")).toContainText(refused);
    await expect(form.locator('input[name="note"]')).toHaveValue("looks right");
  });

  test("by keyboard leaves the focus on its card", async ({ page }) => {
    await page.goto(`/t/${key}/scenarios`);
    const card = page.locator("#scen-S1");
    const reject = card.locator('button[value="rejected"]');
    await reject.focus();
    await page.keyboard.press("Enter");
    await expect(card).toContainText("rejected");
    await expect(reject).toBeFocused();
  });

  test("does not take the focus back from a person who moved on", async ({ page }) => {
    let answer = () => {};
    const wait = new Promise<void>((done) => (answer = done));
    await page.route("**/verdict?*", async (r) => { await wait; await r.continue(); });
    await page.goto(`/t/${key}/scenarios`);
    const card = page.locator("#scen-S1");
    await card.locator('button[value="rejected"]').focus();
    await page.keyboard.press("Enter");
    await expect(card.locator('button[value="rejected"]')).toBeDisabled();
    await card.locator("summary").first().focus();
    answer();
    await expect(card).toContainText("rejected");
    await expect(card.locator('button[value="rejected"]')).toBeEnabled();
    await expect(card.locator('button[value="rejected"]')).not.toBeFocused();
  });

  test("that gets no answer says so and keeps the note", async ({ page }) => {
    await page.route("**/verdict?*", (r) => r.abort("connectionreset"));
    await page.goto(`/t/${key}/scenarios`);
    const form = page.locator("#scen-S1 .t-scen-judge");
    await form.locator('input[name="note"]').fill("off by one row");
    await form.locator('button[value="rejected"]').focus();
    await page.keyboard.press("Enter");
    await expect(form.locator(".t-form-error")).toContainText("No answer from the server");
    await expect(form.locator('input[name="note"]')).toHaveValue("off by one row");
    await expect(form.locator('button[value="rejected"]')).toBeFocused();

    await page.unroute("**/verdict?*");
    await page.keyboard.press("Enter");
    await expect(page.locator("#scen-S1")).toContainText("rejected");
    await expect(form.locator(".t-form-error")).toHaveCount(0);
  });

  test("takes one press: both buttons are off during the request", async ({ page }) => {
    let answer = () => {};
    const wait = new Promise<void>((done) => (answer = done));
    let sent = 0;
    await page.route("**/verdict?*", async (r) => { sent++; await wait; await r.continue(); });
    await page.goto(`/t/${key}/scenarios`);
    const card = page.locator("#scen-S1");
    await card.locator('button[value="accepted"]').click();
    await expect(card.locator('button[value="accepted"]')).toBeDisabled();
    await expect(card.locator('button[value="rejected"]')).toBeDisabled();
    await card.locator('button[value="rejected"]').click({ force: true }); // a second press does nothing
    answer();
    await expect(card).toContainText("accepted");
    await expect(card.locator('button[value="rejected"]')).toBeEnabled();
    expect(sent).toBe(1);
  });

  test("so does the comment form", async ({ page }) => {
    let answer = () => {};
    const wait = new Promise<void>((done) => (answer = done));
    await page.route("**/comments", async (r) => { if (r.request().method() === "POST") await wait; await r.continue(); });
    await page.goto(`/t/${key}`);
    const form = page.locator("form").filter({ has: page.locator('button[value="comment"]') });
    await form.locator("textarea").fill("read it");
    await form.locator('button[value="comment"]').click();
    await expect(form.locator('button[value="comment"]')).toBeDisabled();
    await expect(form.locator('button[value="command"]')).toBeDisabled();
    answer();
    await expect(form.locator('button[value="comment"]')).toBeEnabled();
  });

  test("is refused on the phone, and the next hold shows the note again", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/t/${key}/scenarios`);
    const form = page.locator("#scen-S1 .t-scen-judge");
    const note = page.locator(".t-hold-dlg textarea");
    const hold = async () => {
      await form.locator('button[value="rejected"]').click({ delay: 900 });
      await expect(note).toBeVisible();
    };
    await hold();
    await note.fill("off by one row");
    await answer(request, "fail");
    await page.waitForTimeout(2500); // the push came, and the page waits with it
    await page.locator(".t-hold-act button").last().click();
    await expect(form.locator(".t-form-error")).toContainText(refused);
    await expect(form.locator('input[name="note"]')).toHaveValue("");
    await page.waitForTimeout(2500); // the held refresh does not take the refusal away
    await hold();
    await expect(note).toHaveValue("off by one row");
  });
});
