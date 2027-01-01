// covers: internal/task/views internal/tasktier/views/task_block* internal/tasktier/views/tier_row* internal/runner/views/session* internal/runner/views/runs* internal/agent/views/plan_review* internal/agentevent/views/dispatch* internal/admin/views static/js/app.js
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import {
  askQuestionAPI,
  cleanupTestProjects,
  createProjectAPI,
  createTaskAPI,
  deleteProjectAPI,
  expectPushKeepsCursor,
  pairMachineAPI,
  hasToolAPI,
  modelAddress,
  publishPageAPI,
  pushAll,
  revokeMachineAPI,
  startModelAPI,
  uniqueName,
} from "./helpers";

// addAgentContext tags a task the way the owner does, so its page offers runs.
async function addAgentContext(page: Page, taskId: string): Promise<void> {
  await page.goto(`/tasks/${taskId}`);
  await page.locator("#task-tag-input").fill("agent");
  await page.getByRole("button", { name: "Add tag" }).click();
  await expect(page.getByRole("button", { name: "Remove tag agent" })).toBeVisible();
}

// A push that refreshes the live cards of a task page must never take the
// cursor from a field the owner is typing in, nor drop what was typed.
test.describe("Typing is never interrupted by a push", () => {
  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });

  test("comment and answer fields keep focus and text while the page refreshes", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Typ"));
    const { id, key } = await createTaskAPI(request, projectId, "TypingTask");
    await askQuestionAPI(request, key, "Which colour should the button have?");

    await expectPushKeepsCursor(page, `/tasks/${id}`, [
      'textarea[name="body"]',
      '#task-questions textarea[name="answer"]',
    ]);
    await deleteProjectAPI(request, projectId);
  });

  test("every editor of the task page keeps focus and text while the page refreshes", async ({
    page,
    request,
  }) => {
    test.setTimeout(120_000);
    const projectId = await createProjectAPI(request, uniqueName("Edt"));
    const { id } = await createTaskAPI(request, projectId, "EditorTask");
    const url = `/tasks/${id}`;
    await expectPushKeepsCursor(page, url, ["#task-tag-input", '#subtask-section input[name="title"]']);
    // The button that opens each editor, and its fields.
    const editors: [string, string[]][] = [
      ['button:has-text("+ SCENARIO")', ['#scen-add textarea[name="text"]']],
      ['button:has-text("+ LINK")', ['#link-add input[name="url"]', '#link-add input[name="title"]', '#link-add input[name="note"]']],
      ['[hx-get$="/inline/title/edit"]', ['main [name="title"]:not([id^="sub-"]):visible']],
      ["#task-status", ['#task-status select[name="status"]']],
      ["#task-type", ['#task-type select[name="type"]']],
      ["#task-priority", ['#task-priority select[name="priority"]']],
      ["#task-assignee", ["#task-assignee-select"]],
      ['[aria-label="Edit description"]', ['main textarea[name="description"]']],
      ['[hx-get$="/source/edit"]', ["#task-source input:visible"]],
      ['[aria-label="Edit schedule"]', ["#gtd-panel input:visible"]],
      ['[hx-get$="/tab/room"]', ["#room-text"]],
      ['[hx-get$="/tab/related"]', ["#tab-content form input:visible"]],
    ];
    for (const [button, fields] of editors) {
      await expectPushKeepsCursor(page, url, fields, { open: (p) => p.locator(button).first().click() });
    }
    await deleteProjectAPI(request, projectId);
  });

  test("a field that the owner left is not focused again by a push", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Lft"));
    const { id } = await createTaskAPI(request, projectId, "LeftTask");
    await page.goto(`/tasks/${id}`);
    await page.waitForTimeout(1000); // the parts that load after the page
    await page.locator("#task-tag-input").click();
    await page.locator("#task-tag-input").click(); // a second press inside is not leaving
    await pushAll(page);
    await expect(page.locator("#task-tag-input")).toBeFocused();
    // The gap right of the page's columns: nothing there takes the focus.
    await page.mouse.click(page.viewportSize()!.width - 3, 400);
    await expect(page.locator("body")).toBeFocused();
    await pushAll(page);
    await expect(page.locator("body")).toBeFocused();
    await deleteProjectAPI(request, projectId);
  });

  test("the Source button keeps focus when the row refreshes itself", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Src"));
    const { id } = await createTaskAPI(request, projectId, "SourceFocusTask");
    // The refresh replaces the row's button; focus must be on the new one.
    await expectPushKeepsCursor(page, `/tasks/${id}`, ["#task-source button"], { replaced: true });
    await deleteProjectAPI(request, projectId);
  });

  test("tier controls keep focus when the tier file was read", async ({ page, request }) => {
    test.setTimeout(120_000);
    const projectId = await createProjectAPI(request, uniqueName("Tir"));
    const repo = await request.post(`/projects/${projectId}/agent-routes`, { form: { kind: "git_remote", pattern: "github.com/acme/app", label: "" } });
    expect(repo.ok()).toBeTruthy();
    const { id } = await createTaskAPI(request, projectId, "TierFocusTask");
    await expectPushKeepsCursor(page, `/tasks/${id}`, ["#task-tier-link"], { replaced: true });
    await expectPushKeepsCursor(
      page,
      `/projects/${projectId}`,
      ["#task-tiers-project", "#task-tiers-mine", "#task-tiers-gates", "#task-tiers-calibration", "#task-tiers-source"],
      { replaced: true }
    );
    await deleteProjectAPI(request, projectId);
  });

  test("a start goes to the machine that was picked, whatever refreshed in between", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Run"));
    const { id, key } = await createTaskAPI(request, projectId, "MachineTask");
    await addAgentContext(page, id);
    const machine = page.locator("#task-runs-runner");
    const paired: string[] = [];
    try {
      const alpha = await pairMachineAPI(request, "alpha");
      paired.push(alpha);
      const beta = await pairMachineAPI(request, "beta", ["test"]);
      paired.push(beta);
      // No login is picked: these machines have none.
      await expectPushKeepsCursor(page, `/tasks/${id}`, ["#task-runs-runner"], { replaced: true });

      // The hub takes this only from its own page.
      const status = await page.evaluate(
        async (form) => (await fetch("/settings/runners/defaults", { method: "POST", headers: { "HX-Request": "true" }, body: new URLSearchParams(form) })).status,
        { project: key.split("-")[0], mode: "hands-on", runner: alpha }
      );
      expect(status).toBe(200);
      await page.goto(`/tasks/${id}`);
      await expect(machine).toHaveValue(alpha);
      await machine.selectOption(""); // any machine, not the default one
      await pushAll(page);
      await pushAll(page);
      await expect(machine).toHaveValue("");

      // The server refuses this start; the next press must not go elsewhere.
      await machine.selectOption(beta);
      await pushAll(page);
      page.once("dialog", (d) => d.accept());
      const start = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/runs/hands-on"));
      await page.locator("#task-runs-hands-on").click();
      expect(new URLSearchParams((await start).postData() ?? "").get("runner")).toBe(beta);
      await expect(page.locator("#task-runs .t-form-error")).toContainText("cannot do hands-on runs");
      await expect(machine).toHaveValue(beta);

      await revokeMachineAPI(request, beta);
      paired.pop();
      await pushAll(page);
      const gone = page.locator("#task-runs [data-gone-pick]");
      await expect(gone).toContainText("beta");
      await pushAll(page);
      await expect(gone).toContainText("beta"); // still there after the next refresh
    } finally {
      for (const m of paired) await revokeMachineAPI(request, m);
    }
    await deleteProjectAPI(request, projectId);
  });

  test("the row says so when the picked machine is gone and one without a default is left", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Gon"));
    const { id } = await createTaskAPI(request, projectId, "GoneTask");
    const sub = await createTaskAPI(request, projectId, "OtherTask", { parentTaskID: id });
    await addAgentContext(page, id);
    await addAgentContext(page, sub.id);
    const paired: string[] = [];
    try {
      paired.push(await pairMachineAPI(request, "alpha"));
      const beta = await pairMachineAPI(request, "beta");
      paired.push(beta);
      await page.goto(`/tasks/${id}`);
      await expect(page.locator("#task-runs-runner")).toBeVisible();
      await page.waitForTimeout(1000); // the row loads after the page and only then listens
      await page.locator("#task-runs-runner").selectOption(beta);
      await revokeMachineAPI(request, beta);
      paired.pop();
      await pushAll(page);
      await expect(page.locator("#task-runs-runner")).toHaveCount(0); // nothing left to pick from
      await expect(page.locator("#task-runs [data-gone-pick]")).toHaveText("beta is no longer available, the start will not use it");
      await pushAll(page);
      await expect(page.locator("#task-runs [data-gone-pick]")).toHaveCount(1);

      // The link does not reload the page; the other task never had this pick.
      await page.evaluate(() => void ((window as any).samePage = true));
      await page.getByRole("link", { name: "OtherTask" }).first().click();
      await page.waitForURL((u) => u.pathname.includes(sub.id) || u.pathname.includes(sub.key));
      await expect(page.locator("#task-runs-hands-on")).toBeVisible();
      await page.waitForTimeout(1000);
      expect(await page.evaluate(() => (window as any).samePage)).toBe(true);
      await expect(page.locator("[data-gone-pick]")).toHaveCount(0);
    } finally {
      for (const m of paired) await revokeMachineAPI(request, m);
    }
    await deleteProjectAPI(request, projectId);
  });

  test("the fields of the admin page keep focus and text", async ({ page }) => {
    test.skip(!process.env.FEEDBACK_ADMIN_EMAILS, "The test user is not an owner of this hub, so no /admin");
    await expectPushKeepsCursor(page, "/admin", ['main input[name="q"]', "#pages-target", "#pages-reason"], { still: true });
  });

  test("the subtask editor of a plan review keeps focus and text", async ({ page, request }) => {
    test.skip(!modelAddress, "This hub has no model that a test can play");
    test.setTimeout(120_000);
    const projectId = await createProjectAPI(request, uniqueName("Pln"));
    const { id } = await createTaskAPI(request, projectId, "PlanTask");
    const model = await startModelAPI((asked) => {
      if (!JSON.stringify(asked.system).includes("You are a planning agent")) return undefined;
      const step = { complexity: "low", dependsOn: [], fileOwnership: [], rationale: "It comes first." };
      return Promise.resolve(JSON.stringify({
        subtasks: [{ ...step, order: 1, title: "Cut the boards", description: "Six of them" }],
        totalComplexity: "low", estimatedEffort: "1 hour",
      }));
    });
    try {
      const asked = await request.post(`/tasks/${id}/plan`);
      expect(asked.ok(), await asked.text()).toBeTruthy();
      const url = `/tasks/${id}/plan/review`;
      await expect.poll(async () => (await request.get(url)).status(), { message: "the plan is stored", timeout: 45_000 }).toBe(200);
      await expectPushKeepsCursor(page, url, ["#st-title-1", "#st-desc-1", "#st-cx-1"], {
        still: true,
        open: (p) => p.getByRole("button", { name: "Edit subtask 1" }).click(),
      });
    } finally {
      await model.stop();
    }
    await deleteProjectAPI(request, projectId);
  });

  test("the dispatch field keeps focus and text, also while a dispatch runs and ends", async ({ page }) => {
    test.skip(!modelAddress, "This hub has no model that a test can play");
    test.setTimeout(60_000);
    const field = page.locator("#dispatch-in");
    const result = page.locator("#dispatch-result");
    await expectPushKeepsCursor(page, "/sessions", ["#dispatch-in"]);

    let reply = (_: string) => {};
    const replied = new Promise<string>((resolve) => (reply = resolve));
    const model = await startModelAPI((asked) =>
      asked.tools?.some((tool: { name: string }) => tool.name === "list_sessions") ? replied : undefined
    );
    try {
      await expectPushKeepsCursor(page, "/sessions", ["#dispatch-in"], {
        open: async () => {
          await field.fill("tell nobody to rest");
          await field.press("Enter");
          await expect(result).toContainText("Dispatch queued.");
          await expect(field, "ready for the next instruction").toHaveValue("");
        },
      });
      await expect(result, "it still runs").toContainText("Dispatch queued.");
      reply("Nobody to tell.");
      await expect(result).toContainText("Nobody to tell.", { timeout: 15_000 });
      await expect(field).toBeFocused();
      await expect(field).toHaveValue("half a sentence");
    } finally {
      await model.stop();
    }
  });

  test("a page opened in the Pages panel is not loaded again by a refresh", async ({
    page,
    request,
  }) => {
    test.skip(!(await hasToolAPI(request, "page_upload_url")), "This hub has no PAGES_BASE_URL, so no task pages");
    const projectId = await createProjectAPI(request, uniqueName("Pag"));
    const { id, key } = await createTaskAPI(request, projectId, "PageTask");
    await publishPageAPI(request, key, '<!doctype html><title>Pick</title><input aria-label="note">');

    await page.goto(`/tasks/${id}`);
    await page.locator("#task-pages details summary").click();
    const note = page.frameLocator("#task-pages iframe").getByLabel("note");
    await note.click();
    await note.pressSequentially("half a sentence");
    await pushAll(page);
    // A frame that was loaded again would be empty.
    await expect(note).toHaveValue("half a sentence");
    await expect(note).toBeFocused();
    await deleteProjectAPI(request, projectId);
  });
});

// Use a session visible to the authenticated test user. A push does not
// require a live runner because the browser reads the saved hub window.
test("runner session keeps keyboard focus during a live update", async ({ page }) => {
  const id = process.env.RUNNER_SESSION_ID;
  test.skip(!id, "Set RUNNER_SESSION_ID to a stored run in the test project");
  await page.goto(`/runner-sessions/${id}`);
  const link = page.locator("#runner-session-task");
  await link.focus();
  const refreshed = page.waitForResponse((response) =>
    response.url().includes(`/runner-sessions/${id}?`) && response.ok()
  );
  await page.locator("#runner-session").evaluate((panel) => {
    const event = panel.getAttribute("hx-trigger")?.match(/session-changed-[a-f0-9]{24}/)?.[0];
    if (!event) throw new Error("Missing live session trigger");
    panel.setAttribute("data-before-push", "true");
    document.body.dispatchEvent(new CustomEvent(event));
  });
  await refreshed;
  await expect(page.locator("#runner-session[data-before-push]")).toHaveCount(0);
  await expect(link).toBeFocused();
});
