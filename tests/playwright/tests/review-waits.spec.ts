// covers: internal/task/views/review* internal/reaction/views internal/taskreview/views internal/release/views/task*
import { expect, test } from "./user";
import { callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, sendHookAPI, uniqueName } from "./helpers";

// A reviewed task that cannot be closed yet says what it waits for.
test.describe("What a reviewed task waits for", () => {
  let projectId = "";
  let task = { id: "", key: "" };
  let dep = { id: "", key: "" };
  // An ok counts only when iamhero knows who gave it and that the reviewer is
  // not the author: both name their session, as Codex does.
  const author = "codex-review-waits-author";
  const reviewer = "codex-review-waits-reviewer";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Wai"));
    dep = await createTaskAPI(request, projectId, "Goes first");
    task = await createTaskAPI(request, projectId, "Is reviewed");
    for (const session_id of [author, reviewer]) {
      await sendHookAPI(request, { session_id, hook_event_name: "SessionStart", cwd: "/work/acme" });
    }
    await callToolAPI(request, "update_task", { task_key: task.key, depends_on: [dep.key] });
    await callToolAPI(request, "claim_task", { task_key: task.key, session_id: author });
    await callToolAPI(request, "report_progress", {
      task_key: task.key, state: "ready_for_review", summary: "Built.", commits: [{ sha: "aaaaaaa1" }],
    });
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  const ok = (key: string) => ({ task_key: key, verdict: "ok", summary: "Fine.", session_id: reviewer });

  test("an open list of tasks follows the verdict, a question and a newer commit", async ({ page, request }) => {
    // It waits for another task, so it is on hold: not among the tasks to check.
    await page.goto("/review");
    await expect(page.locator(`#row-${task.id}`)).toHaveCount(0);
    await page.goto(`/all?project=${projectId}`);
    const row = page.locator(`#row-${task.id}`);
    const mark = row.locator(".t-ok-wait");
    await expect(row).toBeVisible();
    await expect(mark).toHaveCount(0);
    await page.waitForTimeout(1000); // the page's stream is open

    await callToolAPI(request, "review_task", ok(task.key));
    await expect(mark).toHaveText(`ok, waits for ${dep.key}`);
    await expect(row.locator(`a[href="/t/${dep.key}"]`)).toHaveCount(1);

    await callToolAPI(request, "ask_owner", { task_key: task.key, questions: [{ text: "Which colour?", why: "It is seen.", recommended: "Green.", tried: "Nothing to look up.", owner_hands: "The answer.", kind: "access" }] });
    await expect(mark).toHaveText(`ok, waits for ${dep.key} and you`);

    await callToolAPI(request, "report_progress", { task_key: task.key, state: "ready_for_review", summary: "More.", commits: [{ sha: "bbbbbbb2" }] });
    await expect(mark).toHaveCount(0);
  });

  test("an open task page follows the verdict and the task it waits for", async ({ page, request }) => {
    await page.goto(`/tasks/${task.id}`);
    const mark = page.locator("#task-head .t-ok-wait");
    await page.waitForTimeout(1000); // the page's stream is open
    await expect(mark).toHaveCount(0);

    await callToolAPI(request, "review_task", ok(task.key));
    await expect(mark).toHaveText(`ok, waits for ${dep.key}`);

    await callToolAPI(request, "update_task", { task_key: dep.key, status: "cancelled", reason: "Not needed." });
    await expect(mark).toHaveCount(0);
  });

  test("an open title editor survives a change of the task it waits for", async ({ page, request }) => {
    await callToolAPI(request, "review_task", ok(task.key));
    await page.goto(`/tasks/${task.id}`);
    await page.waitForTimeout(1000); // the page's stream is open
    await page.locator("#task-title-btn").click();
    const field = page.locator("#task-title input[type=text]");
    await field.fill("Half typed");
    await callToolAPI(request, "update_task", { task_key: dep.key, status: "cancelled", reason: "Not needed." });
    await page.waitForTimeout(2000); // time for the push to do its harm
    await expect(field).toHaveValue("Half typed");
  });

  test("the subtask list of the parent follows the verdict and a task opened again", async ({ page, request }) => {
    const parent = await createTaskAPI(request, projectId, "The parent");
    await callToolAPI(request, "update_task", { task_key: task.key, parent_key: parent.key });
    await page.goto(`/tasks/${parent.id}`);
    const mark = page.locator("#subtask-section .t-ok-wait");
    await expect(page.locator("#subtask-section")).toContainText(task.key);
    await page.waitForTimeout(1000); // the page's stream is open
    await expect(mark).toHaveCount(0);

    await callToolAPI(request, "review_task", ok(task.key));
    await expect(mark).toHaveText(`ok, waits for ${dep.key}`);
    await callToolAPI(request, "update_task", { task_key: dep.key, status: "cancelled", reason: "Not needed." });
    await expect(mark).toHaveCount(0);
    await callToolAPI(request, "update_task", { task_key: dep.key, status: "todo" });
    await expect(mark).toHaveText(`ok, waits for ${dep.key}`);
  });

  test("the link opens the task it waits for", async ({ page, request }) => {
    await callToolAPI(request, "review_task", ok(task.key));
    for (const from of [`/all?project=${projectId}`, `/tasks/${task.id}`]) {
      await page.goto(from);
      await page.locator(".t-ok-wait a", { hasText: dep.key }).click();
      await expect(page).toHaveURL(new RegExp(`/tasks/${dep.id}$`));
    }
  });

  test.describe("on a phone", () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

    test("a focused link leaves the title of its row in place", async ({ page, request }) => {
      await callToolAPI(request, "review_task", ok(task.key));
      await page.goto(`/all?project=${projectId}`);
      const link = page.locator(".t-ok-wait a", { hasText: dep.key });
      await link.focus();
      await link.evaluate((a) => a.scrollIntoView({ block: "center" }));
      expect(await link.evaluate((a) => a.closest("td")!.scrollTop)).toBe(0);
      // The title right above the link still opens its own task.
      const hit = await link.evaluate((a) => {
        const b = a.getBoundingClientRect();
        return document.elementFromPoint(b.x + b.width / 2, b.y - 9)?.closest("a") === a;
      });
      expect(hit).toBe(false);
    });
  });
});
