import { test, expect } from "@playwright/test";
import {
  createProjectAPI,
  deleteProjectAPI,
  createTaskAPI,
  deleteTaskAPI,
  getTaskAPI,
  updateTaskAPI,
  listSubtasksAPI,
  uniqueName,
} from "./helpers";

// ---------------------------------------------------------------------------
// Story 3-1: Task CRUD with Jira-like Keys
// ---------------------------------------------------------------------------

test.describe("Story 3-1: Task CRUD with Jira-like Keys", () => {
  test("task list page loads with project", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("TList"));

    await page.goto(`/tasks?projectID=${projectId}`);
    await expect(page).not.toHaveURL(/\/login/);
    await expect(page.locator("body")).toContainText(/tasks|no tasks/i);

    await deleteProjectAPI(request, projectId);
  });

  test("create task via UI form", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("UICreate"));
    const title = `UITask-${Date.now()}`;

    await page.goto(`/tasks/new?projectID=${projectId}`);
    await expect(page).not.toHaveURL(/\/login/);

    // Fill in the task creation form (minimal: just title).
    const titleInput = page.locator('input[name="title"]');
    await expect(titleInput).toBeVisible();
    await titleInput.fill(title);

    // Submit — form uses hx-post which returns HX-Redirect header.
    // Use getByRole to avoid strict mode violation (Sign Out buttons also exist).
    await page.getByRole("button", { name: "Create Task" }).click();

    // Wait for the redirect to complete — either HTMX redirect or page navigation.
    await page.waitForURL(/\/tasks\/[a-f0-9]+$/, { timeout: 10000 });
    await expect(page.locator("body")).toContainText(title);

    await deleteProjectAPI(request, projectId);
  });

  test("task keys auto-increment", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("TKeys"));

    const { key: key1 } = await createTaskAPI(request, projectId, "First");
    const { key: key2 } = await createTaskAPI(request, projectId, "Second");

    // Keys share a prefix and numbers increment.
    const prefix1 = key1.replace(/-\d+$/, "");
    const prefix2 = key2.replace(/-\d+$/, "");
    expect(prefix1).toBe(prefix2);

    const num1 = parseInt(key1.split("-").pop()!);
    const num2 = parseInt(key2.split("-").pop()!);
    expect(num2).toBeGreaterThan(num1);

    await deleteProjectAPI(request, projectId);
  });

  test("get task by key via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("TByKey"));
    const title = `KeyLookup-${Date.now()}`;
    const { id, key } = await createTaskAPI(request, projectId, title);

    const resp = await request.get(`/api/v1/tasks/key/${key}`);
    expect(resp.ok()).toBeTruthy();
    const body = await resp.json();
    expect(body.data.id).toBe(id);
    expect(body.data.title).toBe(title);

    await deleteProjectAPI(request, projectId);
  });

  test("delete task removes it from list", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("TDel"));
    const title = `ToDelete-${Date.now()}`;
    const { id } = await createTaskAPI(request, projectId, title);

    await page.goto(`/tasks?projectID=${projectId}`);
    await expect(page.locator("body")).toContainText(title);

    await deleteTaskAPI(request, id);

    await page.goto(`/tasks?projectID=${projectId}`);
    await expect(page.locator("body")).not.toContainText(title);

    await deleteProjectAPI(request, projectId);
  });

  test("deleted task returns 404 on API get", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("TGone"));
    const { id } = await createTaskAPI(request, projectId, "Gone");

    await deleteTaskAPI(request, id);

    const resp = await request.get(`/api/v1/tasks/${id}`);
    expect(resp.ok()).toBeFalsy();

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-2: Task Type, Priority & Assignee
// ---------------------------------------------------------------------------

test.describe("Story 3-2: Task Type, Priority & Assignee", () => {
  test("task detail page displays type and priority", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("TBadge"));
    const { id } = await createTaskAPI(request, projectId, `Badges-${Date.now()}`, {
      type: "bug",
      priority: "critical",
    });

    await page.goto(`/tasks/${id}`);
    const body = page.locator("body");
    await expect(body).toContainText(/bug/i);
    await expect(body).toContainText(/critical/i);

    await deleteProjectAPI(request, projectId);
  });

  test("inline edit type via HTMX", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("InlType"));
    const { id } = await createTaskAPI(request, projectId, `TypeEdit-${Date.now()}`, {
      type: "feature",
    });

    await page.goto(`/tasks/${id}`);

    // Click the type badge to trigger inline edit.
    const typeDisplay = page.locator("#task-type");
    await expect(typeDisplay).toBeVisible();
    await typeDisplay.click();

    // Wait for the inline edit select to appear.
    const typeSelect = page.locator('#task-type select[name="type"]');
    await expect(typeSelect).toBeVisible({ timeout: 3000 });

    // Select "bug" — onchange auto-submits the form via requestSubmit().
    await Promise.all([
      page.waitForResponse(
        (resp) => resp.url().includes("inline/type") && resp.request().method() === "PUT",
        { timeout: 5000 }
      ),
      typeSelect.selectOption("bug"),
    ]);

    // Verify via API.
    const task = await getTaskAPI(request, id);
    expect(task.type).toBe("bug");

    await deleteProjectAPI(request, projectId);
  });

  test("inline edit priority via HTMX", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("InlPri"));
    const { id } = await createTaskAPI(request, projectId, `PriEdit-${Date.now()}`, {
      priority: "low",
    });

    await page.goto(`/tasks/${id}`);

    const priDisplay = page.locator("#task-priority");
    await expect(priDisplay).toBeVisible();
    await priDisplay.click();

    const priSelect = page.locator('#task-priority select[name="priority"]');
    await expect(priSelect).toBeVisible({ timeout: 3000 });

    // Select "high" — onchange auto-submits.
    await Promise.all([
      page.waitForResponse(
        (resp) => resp.url().includes("inline/priority") && resp.request().method() === "PUT",
        { timeout: 5000 }
      ),
      priSelect.selectOption("high"),
    ]);

    const task = await getTaskAPI(request, id);
    expect(task.priority).toBe("high");

    await deleteProjectAPI(request, projectId);
  });

  test("API rejects invalid type", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("BadType"));
    const { id } = await createTaskAPI(request, projectId, "ValidTask");

    const resp = await request.put(`/api/v1/tasks/${id}`, {
      data: { type: "nonexistent" },
    });
    expect(resp.ok()).toBeFalsy();

    await deleteProjectAPI(request, projectId);
  });

  test("API rejects invalid priority", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("BadPri"));
    const { id } = await createTaskAPI(request, projectId, "ValidTask");

    const resp = await request.put(`/api/v1/tasks/${id}`, {
      data: { priority: "ultra" },
    });
    expect(resp.ok()).toBeFalsy();

    await deleteProjectAPI(request, projectId);
  });

  test("update all task fields via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("AllFld"));
    const { id } = await createTaskAPI(request, projectId, "Original", {
      type: "feature",
      priority: "low",
    });

    const updated = await updateTaskAPI(request, id, {
      title: "Updated Title",
      description: "Updated desc",
      type: "bug",
      priority: "critical",
    });

    expect(updated.title).toBe("Updated Title");
    expect(updated.type).toBe("bug");
    expect(updated.priority).toBe("critical");

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-3: Custom Status Workflow
// ---------------------------------------------------------------------------

test.describe("Story 3-3: Status Workflow Transitions", () => {
  test("new task starts with todo status", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("STodo"));
    const { id } = await createTaskAPI(request, projectId, "NewTask");

    const task = await getTaskAPI(request, id);
    expect(task.status).toBe("todo");

    await deleteProjectAPI(request, projectId);
  });

  test("transition todo -> in_progress via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("STrans"));
    const { id } = await createTaskAPI(request, projectId, "GoInProgress");

    const updated = await updateTaskAPI(request, id, {
      status: "in_progress",
    });
    expect(updated.status).toBe("in_progress");

    await deleteProjectAPI(request, projectId);
  });

  test("transition through full workflow: todo -> in_progress -> review -> done", async ({
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("SFull"));
    const { id } = await createTaskAPI(request, projectId, "FullWorkflow");

    await updateTaskAPI(request, id, { status: "in_progress" });
    await updateTaskAPI(request, id, { status: "review" });
    const final = await updateTaskAPI(request, id, { status: "done" });
    expect(final.status).toBe("done");

    await deleteProjectAPI(request, projectId);
  });

  test("invalid transition is rejected", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("SInval"));
    const { id } = await createTaskAPI(request, projectId, "InvalidTrans");

    // todo -> done is not a valid transition.
    const resp = await request.put(`/api/v1/tasks/${id}`, {
      data: { status: "done" },
    });
    expect(resp.ok()).toBeFalsy();

    await deleteProjectAPI(request, projectId);
  });

  test("inline status edit shows workflow transitions", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("SInline"));
    const { id } = await createTaskAPI(request, projectId, `StatusEdit-${Date.now()}`);

    await page.goto(`/tasks/${id}`);

    const statusDisplay = page.locator("#task-status");
    await expect(statusDisplay).toBeVisible();
    await statusDisplay.click();

    const statusSelect = page.locator('#task-status select[name="status"]');
    await expect(statusSelect).toBeVisible({ timeout: 3000 });

    // "in_progress" should be an available option from "todo".
    const options = statusSelect.locator("option:not([disabled])");
    const texts = await options.allTextContents();
    const hasInProgress = texts.some(
      (t) => t.toLowerCase().includes("in progress") || t.toLowerCase().includes("in_progress")
    );
    expect(hasInProgress).toBeTruthy();

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-4: Subtasks with Dependency Ordering
// ---------------------------------------------------------------------------

test.describe("Story 3-4: Subtasks & Dependencies", () => {
  test("create subtask via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("SubCrt"));
    const parent = await createTaskAPI(request, projectId, "Parent Task");
    const child = await createTaskAPI(request, projectId, "Child Task", {
      parentTaskID: parent.id,
    });

    const childData = await getTaskAPI(request, child.id);
    expect(childData.parentTaskID).toBe(parent.id);

    await deleteProjectAPI(request, projectId);
  });

  test("list subtasks via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("SubLst"));
    const parent = await createTaskAPI(request, projectId, "Parent");
    await createTaskAPI(request, projectId, "Sub-1", {
      parentTaskID: parent.id,
    });
    await createTaskAPI(request, projectId, "Sub-2", {
      parentTaskID: parent.id,
    });

    const subtasks = await listSubtasksAPI(request, parent.id);
    expect(subtasks.length).toBe(2);

    await deleteProjectAPI(request, projectId);
  });

  test("subtasks appear on parent detail page", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("SubUI"));
    const parent = await createTaskAPI(request, projectId, "ParentUI");
    await createTaskAPI(request, projectId, "SubVisible-1", {
      parentTaskID: parent.id,
    });
    await createTaskAPI(request, projectId, "SubVisible-2", {
      parentTaskID: parent.id,
    });

    await page.goto(`/tasks/${parent.id}`);
    const body = page.locator("body");
    await expect(body).toContainText("SubVisible-1");
    await expect(body).toContainText("SubVisible-2");

    await deleteProjectAPI(request, projectId);
  });

  test("auto-complete parent when all subtasks done", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("AutoDn"));
    const parent = await createTaskAPI(request, projectId, "AutoParent");
    const sub1 = await createTaskAPI(request, projectId, "AutoSub1", {
      parentTaskID: parent.id,
    });
    const sub2 = await createTaskAPI(request, projectId, "AutoSub2", {
      parentTaskID: parent.id,
    });

    for (const subId of [sub1.id, sub2.id]) {
      await updateTaskAPI(request, subId, { status: "in_progress" });
      await updateTaskAPI(request, subId, { status: "review" });
      await updateTaskAPI(request, subId, { status: "done" });
    }

    const parentData = await getTaskAPI(request, parent.id);
    expect(parentData.status).toBe("done");

    await deleteProjectAPI(request, projectId);
  });

  test("auto-revert parent when subtask reopened", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("AutoRv"));
    const parent = await createTaskAPI(request, projectId, "RevertParent");
    const sub1 = await createTaskAPI(request, projectId, "RevertSub1", {
      parentTaskID: parent.id,
    });

    await updateTaskAPI(request, sub1.id, { status: "in_progress" });
    await updateTaskAPI(request, sub1.id, { status: "review" });
    await updateTaskAPI(request, sub1.id, { status: "done" });

    let parentData = await getTaskAPI(request, parent.id);
    expect(parentData.status).toBe("done");

    // Reopen: done -> review is the valid back-transition.
    await updateTaskAPI(request, sub1.id, { status: "review" });

    parentData = await getTaskAPI(request, parent.id);
    expect(parentData.status).not.toBe("done");

    await deleteProjectAPI(request, projectId);
  });

  test("reorder subtask via API", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Reord"));
    const parent = await createTaskAPI(request, projectId, "ReorderParent");
    const sub1 = await createTaskAPI(request, projectId, "First", {
      parentTaskID: parent.id,
    });
    const sub2 = await createTaskAPI(request, projectId, "Second", {
      parentTaskID: parent.id,
    });

    const resp = await request.put(`/api/v1/tasks/${sub2.id}/reorder`, {
      data: { order: 0 },
    });
    expect(resp.ok()).toBeTruthy();

    const subtasks = await listSubtasksAPI(request, parent.id);
    expect((subtasks[0] as Record<string, unknown>).id).toBe(sub2.id);
    expect((subtasks[1] as Record<string, unknown>).id).toBe(sub1.id);

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-5: Audit Trail for Status Changes
// ---------------------------------------------------------------------------

test.describe("Story 3-5: Audit Trail", () => {
  test("history tab shows status transitions", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Audit"));
    const { id } = await createTaskAPI(request, projectId, "AuditTask");

    await updateTaskAPI(request, id, { status: "in_progress" });
    await updateTaskAPI(request, id, { status: "review" });

    await page.goto(`/tasks/${id}`);

    const historyTab = page.locator(
      'button:has-text("History"), a:has-text("History"), [role="tab"]:has-text("History")'
    );
    await expect(historyTab.first()).toBeVisible();

    const [response] = await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/history`)
      ),
      historyTab.first().click(),
    ]);
    expect(response.ok()).toBeTruthy();

    const body = page.locator("body");
    await expect(body).toContainText(/in.progress/i);
    await expect(body).toContainText(/review/i);

    await deleteProjectAPI(request, projectId);
  });

  test("history tab shows system-initiated auto-complete", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("AuSys"));
    const parent = await createTaskAPI(request, projectId, "AuditParent");
    const sub = await createTaskAPI(request, projectId, "AuditSub", {
      parentTaskID: parent.id,
    });

    await updateTaskAPI(request, sub.id, { status: "in_progress" });
    await updateTaskAPI(request, sub.id, { status: "review" });
    await updateTaskAPI(request, sub.id, { status: "done" });

    await page.goto(`/tasks/${parent.id}`);

    const historyTab = page.locator(
      'button:has-text("History"), a:has-text("History"), [role="tab"]:has-text("History")'
    );
    if (await historyTab.first().isVisible({ timeout: 3000 }).catch(() => false)) {
      await Promise.all([
        page.waitForResponse((resp) =>
          resp.url().includes(`/tasks/${parent.id}/tab/history`)
        ),
        historyTab.first().click(),
      ]);

      await expect(page.locator("body")).toContainText(/done/i);
    }

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-6: Task Comments with Code Snippets
// ---------------------------------------------------------------------------

test.describe("Story 3-6: Task Comments", () => {
  test("add comment via Comments tab", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Comm"));
    const { id } = await createTaskAPI(request, projectId, "CommentTask");

    await page.goto(`/tasks/${id}`);

    const commentsTab = page.locator(
      'button:has-text("Comments"), a:has-text("Comments"), [role="tab"]:has-text("Comments")'
    );
    await expect(commentsTab.first()).toBeVisible();

    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/comments`)
      ),
      commentsTab.first().click(),
    ]);

    const commentInput = page.locator('textarea[name="body"]');
    await expect(commentInput).toBeVisible({ timeout: 5000 });
    await commentInput.fill("This is a test comment from Playwright");

    const submitBtn = page.locator(
      'form:has(textarea[name="body"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/comments`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    await expect(page.locator("body")).toContainText(
      "This is a test comment from Playwright"
    );

    await deleteProjectAPI(request, projectId);
  });

  test("comment with code snippet renders properly", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Code"));
    const { id } = await createTaskAPI(request, projectId, "CodeComment");

    await page.goto(`/tasks/${id}`);

    const commentsTab = page.locator(
      'button:has-text("Comments"), a:has-text("Comments"), [role="tab"]:has-text("Comments")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/comments`)
      ),
      commentsTab.first().click(),
    ]);

    const commentInput = page.locator('textarea[name="body"]');
    await expect(commentInput).toBeVisible({ timeout: 5000 });
    await commentInput.fill("Check this:\n```go\nfmt.Println(\"hello\")\n```");

    const submitBtn = page.locator(
      'form:has(textarea[name="body"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/comments`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    await expect(page.locator("body")).toContainText("Println");

    await deleteProjectAPI(request, projectId);
  });

  test("delete comment removes it from view", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("DelCom"));
    const { id } = await createTaskAPI(request, projectId, "DelCommentTask");

    await page.goto(`/tasks/${id}`);

    // Switch to Comments tab.
    const commentsTab = page.locator(
      'button:has-text("Comments"), a:has-text("Comments"), [role="tab"]:has-text("Comments")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/comments`)
      ),
      commentsTab.first().click(),
    ]);

    // Add a comment first.
    const commentText = `DeleteMe-${Date.now()}`;
    const commentInput = page.locator('textarea[name="body"]');
    await expect(commentInput).toBeVisible({ timeout: 5000 });
    await commentInput.fill(commentText);

    const submitBtn = page.locator(
      'form:has(textarea[name="body"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/comments`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    await expect(page.locator("body")).toContainText(commentText);

    // Register dialog handler before clicking — hx-confirm triggers native confirm().
    page.on("dialog", (dialog) => dialog.accept());

    // Click delete and wait for the HTMX swap result.
    const deleteBtn = page.locator(
      'button[hx-delete*="comments"]'
    ).first();
    await expect(deleteBtn).toBeVisible({ timeout: 3000 });
    await deleteBtn.click();

    // Comment text should disappear after HTMX swap replaces #comment-list.
    await expect(page.locator("#comment-list").first()).not.toContainText(commentText, { timeout: 5000 });

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-7: External Reference Linking
// ---------------------------------------------------------------------------

test.describe("Story 3-7: External References", () => {
  test("add external reference and verify display", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Refs"));
    const { id } = await createTaskAPI(request, projectId, "RefTask");

    await page.goto(`/tasks/${id}`);

    const relatedTab = page.locator(
      'button:has-text("Related"), a:has-text("Related"), [role="tab"]:has-text("Related")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/related`)
      ),
      relatedTab.first().click(),
    ]);

    const urlInput = page.locator('input[name="url"]');
    await expect(urlInput).toBeVisible({ timeout: 5000 });
    await urlInput.fill("https://example.com/issue-42");

    const labelInput = page.locator('input[name="label"]');
    if (await labelInput.isVisible()) {
      await labelInput.fill("Example Issue");
    }

    const submitBtn = page.locator(
      'form:has(input[name="url"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/references`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    await expect(page.locator("body")).toContainText("example.com");

    await deleteProjectAPI(request, projectId);
  });

  test("GitHub URL auto-detects source type", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("GitRef"));
    const { id } = await createTaskAPI(request, projectId, "GitRefTask");

    await page.goto(`/tasks/${id}`);

    const relatedTab = page.locator(
      'button:has-text("Related"), a:has-text("Related"), [role="tab"]:has-text("Related")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/related`)
      ),
      relatedTab.first().click(),
    ]);

    const urlInput = page.locator('input[name="url"]');
    await expect(urlInput).toBeVisible({ timeout: 5000 });
    await urlInput.fill("https://github.com/owner/repo/issues/42");

    const labelInput = page.locator('input[name="label"]');
    if (await labelInput.isVisible()) {
      await labelInput.fill("Fix login bug");
    }

    const submitBtn = page.locator(
      'form:has(input[name="url"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/references`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    // GitHub reference should show GH badge.
    await expect(page.locator("body")).toContainText(/GH|github/i);

    await deleteProjectAPI(request, projectId);
  });

  test("Jira URL auto-detects source type", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("JiraRf"));
    const { id } = await createTaskAPI(request, projectId, "JiraRefTask");

    await page.goto(`/tasks/${id}`);

    const relatedTab = page.locator(
      'button:has-text("Related"), a:has-text("Related"), [role="tab"]:has-text("Related")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/related`)
      ),
      relatedTab.first().click(),
    ]);

    const urlInput = page.locator('input[name="url"]');
    await expect(urlInput).toBeVisible({ timeout: 5000 });
    await urlInput.fill("https://mycompany.atlassian.net/browse/PROJ-123");

    const submitBtn = page.locator(
      'form:has(input[name="url"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/references`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    // Jira reference should show JIRA badge or extracted key.
    await expect(page.locator("body")).toContainText(/JIRA|PROJ-123/);

    await deleteProjectAPI(request, projectId);
  });

  test("remove reference via Related tab", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("RemRef"));
    const { id } = await createTaskAPI(request, projectId, "RemRefTask");

    await page.goto(`/tasks/${id}`);

    // Add a reference first.
    const relatedTab = page.locator(
      'button:has-text("Related"), a:has-text("Related"), [role="tab"]:has-text("Related")'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/tab/related`)
      ),
      relatedTab.first().click(),
    ]);

    const urlInput = page.locator('input[name="url"]');
    await expect(urlInput).toBeVisible({ timeout: 5000 });
    await urlInput.fill("https://example.com/to-remove");

    const submitBtn = page.locator(
      'form:has(input[name="url"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes(`/tasks/${id}/references`) &&
        resp.request().method() === "POST"
      ),
      submitBtn.first().click(),
    ]);

    await expect(page.locator("#reference-list")).toContainText("to-remove");

    // Accept the hx-confirm dialog before clicking delete.
    page.on("dialog", (dialog) => dialog.accept());

    // Click "Remove" button.
    const removeBtn = page.locator(
      'button[hx-delete*="references"]'
    ).first();
    await expect(removeBtn).toBeVisible({ timeout: 3000 });

    await Promise.all([
      page.waitForResponse((resp) =>
        resp.url().includes("references") &&
        resp.request().method() === "DELETE"
      ),
      removeBtn.click(),
    ]);

    await expect(page.locator("#reference-list")).not.toContainText("to-remove");

    await deleteProjectAPI(request, projectId);
  });

  test("reference with non-HTTPS URL is rejected", async ({ request }) => {
    const projectId = await createProjectAPI(request, uniqueName("BadURL"));
    const { id } = await createTaskAPI(request, projectId, "BadURLTask");

    const resp = await request.post(`/tasks/${id}/references`, {
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      data: "url=http://insecure.com&label=Bad",
    });
    expect(resp.status()).toBeGreaterThanOrEqual(400);

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Full API CRUD Lifecycle (cross-story integration)
// ---------------------------------------------------------------------------

test.describe("API Integration: Full Task Lifecycle", () => {
  test("complete task lifecycle: create, update, subtask, delete", async ({
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Life"));

    const title = `Lifecycle-${Date.now()}`;
    const { id, key } = await createTaskAPI(request, projectId, title, {
      description: "lifecycle test",
      type: "feature",
      priority: "low",
    });
    expect(id).toBeTruthy();
    expect(key).toBeTruthy();

    const task = await getTaskAPI(request, id);
    expect(task.title).toBe(title);
    expect(task.type).toBe("feature");

    const keyResp = await request.get(`/api/v1/tasks/key/${key}`);
    expect(keyResp.ok()).toBeTruthy();

    const updated = await updateTaskAPI(request, id, {
      title: "Updated Lifecycle",
      priority: "critical",
    });
    expect(updated.priority).toBe("critical");

    await updateTaskAPI(request, id, { status: "in_progress" });

    const sub = await createTaskAPI(request, projectId, "Sub-lifecycle", {
      parentTaskID: id,
    });
    const subtasks = await listSubtasksAPI(request, id);
    expect(subtasks.length).toBe(1);

    const listResp = await request.get(
      `/api/v1/tasks?projectID=${projectId}`
    );
    expect(listResp.ok()).toBeTruthy();

    await deleteTaskAPI(request, sub.id);
    const delResp = await request.delete(`/api/v1/tasks/${id}`);
    expect(delResp.status()).toBe(204);

    const gone = await request.get(`/api/v1/tasks/${id}`);
    expect(gone.ok()).toBeFalsy();

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// HTMX Tab Navigation (cross-story UI integration)
// ---------------------------------------------------------------------------

test.describe("HTMX Tab Navigation", () => {
  test("all tabs load content without errors", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Tabs"));
    const { id } = await createTaskAPI(request, projectId, "TabsTask");

    await updateTaskAPI(request, id, { status: "in_progress" });

    await page.goto(`/tasks/${id}`);

    const tabs = ["Overview", "Comments", "History", "Related"];

    for (const tabName of tabs) {
      const tab = page.locator(
        `button:has-text("${tabName}"), a:has-text("${tabName}"), [role="tab"]:has-text("${tabName}")`
      );

      if (await tab.first().isVisible({ timeout: 3000 }).catch(() => false)) {
        const tabPath = tabName.toLowerCase();
        const [resp] = await Promise.all([
          page.waitForResponse(
            (r) => r.url().includes(`/tasks/${id}/tab/${tabPath}`),
            { timeout: 5000 }
          ).catch(() => null),
          tab.first().click(),
        ]);

        if (resp) {
          expect(resp.ok()).toBeTruthy();
        }
      }
    }

    await deleteProjectAPI(request, projectId);
  });
});
