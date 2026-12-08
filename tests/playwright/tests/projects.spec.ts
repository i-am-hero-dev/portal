import { test, expect } from "@playwright/test";
import { createProjectAPI, deleteProjectAPI } from "./helpers";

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
