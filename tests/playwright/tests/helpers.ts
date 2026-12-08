import { expect } from "@playwright/test";
import type { APIRequestContext, APIResponse } from "@playwright/test";

// apiError extracts a human-readable error message from an API response.
// Server returns {"error":{"code":"...","message":"..."}} on failures.
async function apiError(label: string, resp: APIResponse): Promise<string> {
  let detail = "";
  try {
    const body = await resp.json();
    const err = body.error ?? body;
    detail = err.message
      ? `${err.code ?? resp.status()}: ${err.message}`
      : JSON.stringify(body);
  } catch {
    detail = await resp.text().catch(() => "no body");
  }
  return `${label} [${resp.status()}] ${detail} (${resp.url()})`;
}

// uniqueName generates a project name with a random alphabetic suffix
// to ensure unique JIRA-like key prefixes across test runs.
export function uniqueName(prefix: string): string {
  const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
  let suffix = "";
  for (let i = 0; i < 6; i++) {
    suffix += chars[Math.floor(Math.random() * chars.length)];
  }
  return `${prefix}${suffix}`;
}

// cleanupTestProjects deletes all projects for the current user.
// This is needed because the free tier limits to 1 project.
export async function cleanupTestProjects(
  request: APIRequestContext
): Promise<void> {
  const resp = await request.get("/api/projects");
  if (!resp.ok()) return;
  const body = await resp.json();
  const projects = body.data ?? body ?? [];
  if (!Array.isArray(projects)) return;
  for (const p of projects) {
    const id = p.id ?? p._id;
    if (id) {
      await request.delete(`/api/projects/${id}`);
    }
  }
}

// createProjectAPI creates a project via the JSON API and returns its ID.
// Automatically cleans up existing projects first (free tier = 1 project max).
export async function createProjectAPI(
  request: APIRequestContext,
  name: string
): Promise<string> {
  await cleanupTestProjects(request);

  const resp = await request.post("/api/projects", {
    data: { name, description: "Created by Playwright E2E test" },
  });
  expect(resp.ok(), await apiError("Create project", resp)).toBeTruthy();
  const body = await resp.json();
  const id = body.data?.id ?? body.id;
  expect(id).toBeTruthy();
  return id;
}

// deleteProjectAPI deletes a project via the JSON API.
export async function deleteProjectAPI(
  request: APIRequestContext,
  projectId: string
): Promise<void> {
  await request.delete(`/api/projects/${projectId}`);
}

// createTaskAPI creates a task via the JSON API and returns its id and key.
export async function createTaskAPI(
  request: APIRequestContext,
  projectId: string,
  title: string,
  opts?: {
    description?: string;
    type?: string;
    priority?: string;
    parentTaskID?: string;
  }
): Promise<{ id: string; key: string }> {
  const resp = await request.post("/api/v1/tasks", {
    data: {
      projectID: projectId,
      title,
      description: opts?.description ?? "",
      type: opts?.type ?? "feature",
      priority: opts?.priority ?? "medium",
      parentTaskID: opts?.parentTaskID ?? "",
    },
  });
  expect(resp.ok(), await apiError("Create task", resp)).toBeTruthy();
  const body = await resp.json();
  const data = body.data ?? body;
  expect(data.id).toBeTruthy();
  return { id: data.id, key: data.key };
}

// deleteTaskAPI deletes a task via the JSON API.
export async function deleteTaskAPI(
  request: APIRequestContext,
  taskId: string
): Promise<void> {
  await request.delete(`/api/v1/tasks/${taskId}`);
}

// getTaskAPI retrieves a task by ID.
export async function getTaskAPI(
  request: APIRequestContext,
  taskId: string
): Promise<Record<string, unknown>> {
  const resp = await request.get(`/api/v1/tasks/${taskId}`);
  expect(resp.ok(), await apiError("Get task", resp)).toBeTruthy();
  const body = await resp.json();
  return body.data ?? body;
}

// updateTaskAPI updates a task via the JSON API and returns the updated data.
export async function updateTaskAPI(
  request: APIRequestContext,
  taskId: string,
  data: Record<string, unknown>
): Promise<Record<string, unknown>> {
  const resp = await request.put(`/api/v1/tasks/${taskId}`, { data });
  expect(resp.ok(), await apiError("Update task", resp)).toBeTruthy();
  const body = await resp.json();
  return body.data ?? body;
}

// listSubtasksAPI lists subtasks for a parent task.
export async function listSubtasksAPI(
  request: APIRequestContext,
  parentId: string
): Promise<Array<Record<string, unknown>>> {
  const resp = await request.get(`/api/v1/tasks/${parentId}/subtasks`);
  expect(resp.ok(), await apiError("List subtasks", resp)).toBeTruthy();
  const body = await resp.json();
  return body.data ?? body ?? [];
}
