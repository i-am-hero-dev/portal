// covers: internal/task/views internal/agent/views internal/runner/views/runs*
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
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

// wired waits until htmx has wired what it has just put on the page. It marks new
// content with .htmx-added for some 20 ms; a click or a choice before that is lost.
async function wired(page: Page): Promise<void> {
  await expect(page.locator(".htmx-added")).toHaveCount(0);
}

// openTab opens a tab of the task page and waits for its content. The open tab is
// not a button, so this is for a tab that is not open yet; Comments opens first.
async function openTab(page: Page, id: string, name: string): Promise<void> {
  // The nav is drawn again with its badges right after a tab opens.
  await page.locator("#task-tab-nav:not(:has(> span[hidden]))").waitFor();
  await wired(page);
  const [resp] = await Promise.all([
    page.waitForResponse((r) => new URL(r.url()).pathname === `/tasks/${id}/tab/${name.toLowerCase()}`),
    page.locator("#task-tab-nav").getByRole("button", { name }).click(),
  ]);
  expect(resp.ok()).toBeTruthy();
  await expect(page.locator("#task-tab-nav b", { hasText: name })).toBeVisible();
  await wired(page);
}

// addComment writes a comment in the Comments tab, which is open on a fresh page.
async function addComment(page: Page, id: string, text: string): Promise<void> {
  const form = page.locator(`form[hx-post="/tasks/${id}/comments"]`);
  await form.locator('textarea[name="body"]').fill(text);
  await wired(page);
  const [resp] = await Promise.all([
    page.waitForResponse((r) => r.url().endsWith(`/tasks/${id}/comments`) && r.request().method() === "POST"),
    form.getByRole("button", { name: "Comment", exact: true }).click(),
  ]);
  expect(resp.ok()).toBeTruthy();
}

// addReference opens Related and adds a URL there (the Links form has a field with
// the same name).
async function addReference(page: Page, id: string, url: string, label = ""): Promise<void> {
  await openTab(page, id, "Related");
  const form = page.locator(`form[hx-post="/tasks/${id}/references"]`);
  await form.getByLabel("Reference URL").fill(url);
  await form.getByLabel("Reference label").fill(label);
  const [resp] = await Promise.all([
    page.waitForResponse((r) => r.url().endsWith(`/tasks/${id}/references`) && r.request().method() === "POST"),
    form.getByRole("button", { name: "Add reference" }).click(),
  ]);
  expect(resp.ok()).toBeTruthy();
}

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
    await wired(page);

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
    await wired(page);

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
    await wired(page);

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
    await openTab(page, parent.id, "History");
    await expect(page.locator("#tab-content tbody tr").first()).toContainText(/done/i);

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
    // Come back to the tab from another one, so that the tab itself is used.
    await openTab(page, id, "History");
    await openTab(page, id, "Comments");
    await addComment(page, id, "This is a test comment from Playwright");
    await expect(page.locator("#comment-list")).toContainText("This is a test comment from Playwright");

    await deleteProjectAPI(request, projectId);
  });

  test("comment with code snippet renders properly", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Code"));
    const { id } = await createTaskAPI(request, projectId, "CodeComment");

    await page.goto(`/tasks/${id}`);
    await addComment(page, id, 'Check this:\n```go\nfmt.Println("hello")\n```');
    await expect(page.locator("#comment-list pre code")).toHaveText('fmt.Println("hello")\n');

    await deleteProjectAPI(request, projectId);
  });

  test("delete comment removes it from view", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("DelCom"));
    const { id } = await createTaskAPI(request, projectId, "DelCommentTask");

    await page.goto(`/tasks/${id}`);
    const commentText = `DeleteMe-${Date.now()}`;
    await addComment(page, id, commentText);
    await expect(page.locator("#comment-list")).toContainText(commentText);

    await wired(page);
    // hx-confirm opens the browser's own dialog.
    page.on("dialog", (dialog) => dialog.accept());
    await page.locator("#comment-list").getByRole("button", { name: "Delete comment" }).click();
    await expect(page.locator("#comment-list")).not.toContainText(commentText);
    await expect(page.locator("#comment-list")).toHaveCount(1); // replaced, not nested

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 3-7: External Reference Linking
// ---------------------------------------------------------------------------

test.describe("Story 3-7: External References", () => {
  test("add external reference and verify display", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Refs"));
    const { id } = await createTaskAPI(request, projectId, "RefTask");

    await page.goto(`/tasks/${id}`);
    await addReference(page, id, "https://example.com/issue-42", "Example Issue");
    const row = page.locator("#reference-list li");
    await expect(row).toContainText("Example Issue");
    await expect(row.getByRole("link")).toHaveAttribute("href", "https://example.com/issue-42");

    await deleteProjectAPI(request, projectId);
  });

  test("GitHub URL auto-detects source type", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("GitRef"));
    const { id } = await createTaskAPI(request, projectId, "GitRefTask");

    await page.goto(`/tasks/${id}`);
    await addReference(page, id, "https://github.com/owner/repo/issues/42", "Fix login bug");
    const row = page.locator("#reference-list li");
    await expect(row.locator(".t-chip")).toHaveText("GH");
    await expect(row.locator("b")).toHaveText("owner/repo#42");

    await deleteProjectAPI(request, projectId);
  });

  test("Jira URL auto-detects source type", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("JiraRf"));
    const { id } = await createTaskAPI(request, projectId, "JiraRefTask");

    await page.goto(`/tasks/${id}`);
    await addReference(page, id, "https://mycompany.atlassian.net/browse/PROJ-123");
    const row = page.locator("#reference-list li");
    await expect(row.locator(".t-chip")).toHaveText("JIRA");
    await expect(row.locator("b")).toHaveText("PROJ-123");

    await deleteProjectAPI(request, projectId);
  });

  test("remove reference via Related tab", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("RemRef"));
    const { id } = await createTaskAPI(request, projectId, "RemRefTask");

    await page.goto(`/tasks/${id}`);
    await addReference(page, id, "https://example.com/to-remove");
    await expect(page.locator("#reference-list")).toContainText("to-remove");

    await wired(page);
    // hx-confirm opens the browser's own dialog.
    page.on("dialog", (dialog) => dialog.accept());
    await page.locator("#reference-list").getByRole("button", { name: "Remove" }).click();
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

    for (const [name, content] of [
      ["History", "#tab-content table"],
      ["Related", "#reference-list"],
      ["Comments", "#tab-content textarea[name=body]"], // an empty list has no height
    ]) {
      await openTab(page, id, name);
      await expect(page.locator(content)).toBeVisible();
    }

    await deleteProjectAPI(request, projectId);
  });
});
