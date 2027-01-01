import { expect, request as playwrightRequest, test } from "@playwright/test";
import type { APIRequestContext, APIResponse, Page } from "@playwright/test";
import { createServer } from "node:http";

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
  // A project key is the first 10 letters of the name: a longer prefix would cut the
  // random part off, and a key of an earlier run would come back.
  return `${prefix.slice(0, 4)}${suffix}`;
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

// asAgent runs send with the headers of an agent, whose token is revoked right after.
async function asAgent<T>(request: APIRequestContext, send: (headers: Record<string, string>) => Promise<T>): Promise<T> {
  const made = await request.post("/api/tokens", {
    data: { name: uniqueName("e2e"), scopes: ["tasks:read", "tasks:write"], actorType: "agent" },
  });
  expect(made.ok(), await apiError("Create token", made)).toBeTruthy();
  const { token, data } = await made.json();
  try {
    return await send({ Authorization: `Bearer ${token}` });
  } finally {
    await request.delete(`/api/tokens/${data.id}`);
  }
}

// callMcpAPI sends one MCP request the way an agent does and returns the whole answer.
async function callMcpAPI(request: APIRequestContext, method: string, params: Record<string, unknown>): Promise<Record<string, any>> {
  return asAgent(request, async (headers) => {
    const resp = await request.post("/mcp", {
      headers: { ...headers, Accept: "application/json, text/event-stream" },
      data: { jsonrpc: "2.0", id: 1, method, params },
    });
    const body = await resp.text();
    // The answer is plain JSON or one server-sent event with it.
    return JSON.parse(/^data: (.*)$/m.exec(body)?.[1] ?? body);
  });
}

// sendHookAPI reports one hook event of a Claude Code session; the first one
// makes the session known to the hub.
export async function sendHookAPI(request: APIRequestContext, event: Record<string, unknown>): Promise<void> {
  await asAgent(request, async (headers) => {
    const resp = await request.post("/api/v1/agent-events", { headers, data: event });
    expect(resp.ok(), await apiError("Send hook", resp)).toBeTruthy();
  });
}

// uploadUsageAPI sends what a session used, the way its hook does at the end
// of a turn: one answer of the model per entry, all made now.
export async function uploadUsageAPI(request: APIRequestContext, sessionId: string, answers: { model: string; out: number }[]): Promise<void> {
  const at = new Date().toISOString();
  await asAgent(request, async (headers) => {
    const resp = await request.post("/api/v1/agent-sessions/transcript", {
      headers,
      data: {
        session_id: sessionId,
        event: "Stop",
        turns: [{ at, role: "assistant", text: "done" }],
        usage: answers.map(({ model, out }) => ({ at, model, in: 0, out })),
      },
    });
    expect(resp.ok(), await apiError("Upload usage", resp)).toBeTruthy();
  });
}

// callToolAPI calls one MCP tool and returns its result.
export async function callToolAPI(
  request: APIRequestContext,
  name: string,
  args: Record<string, unknown>
): Promise<Record<string, any>> {
  const answer = await callMcpAPI(request, "tools/call", { name, arguments: args });
  expect(answer.result && !answer.result.isError, `${name}: ${JSON.stringify(answer)}`).toBeTruthy();
  return answer.result.structuredContent ?? {};
}

// hasToolAPI tells whether this hub offers an MCP tool: some need a setting.
export async function hasToolAPI(request: APIRequestContext, name: string): Promise<boolean> {
  const { result } = await callMcpAPI(request, "tools/list", {});
  expect(result?.tools?.length, "the hub lists its tools").toBeGreaterThan(0);
  return result.tools.some((tool: { name: string }) => tool.name === name);
}

// askQuestionAPI puts an open question for the owner on a task.
export async function askQuestionAPI(request: APIRequestContext, taskKey: string, text: string): Promise<void> {
  await callToolAPI(request, "ask_owner", {
    task_key: taskKey,
    questions: [{ text, why: "The test types an answer.", recommended: "Yes.", tried: "Nothing to look up.", owner_hands: "The answer.", kind: "access" }],
  });
}

// uploadAPI sends a file through a one-time link of an MCP upload tool, the way
// the tool's answer says, and returns the result of a direct upload ({file} or {page}).
// With prepare_url the bytes go only to the object storage: when that way is
// broken this fails, it never falls back to sending them to the hub.
export async function uploadAPI(
  request: APIRequestContext,
  tool: "attachment_upload_url" | "page_upload_url",
  args: Record<string, unknown>,
  file: { name: string; mimeType: string; body: string }
): Promise<Record<string, any>> {
  const link = await callToolAPI(request, tool, args);
  if (process.env.E2E_DIRECT_UPLOADS) expect(link.prepare_url, `${tool} offers the direct way on this hub`).toBeTruthy();
  const buffer = Buffer.from(file.body);
  // Without the session of the test user: an agent has only the link, and the
  // storage must get no cookie or header of the hub.
  const anyone = await playwrightRequest.newContext({
    baseURL: test.info().project.use.baseURL, storageState: { cookies: [], origins: [] }, extraHTTPHeaders: {},
  });
  try {
    if (!link.prepare_url) {
      const resp = await anyone.post(new URL(link.upload_url).pathname, {
        multipart: { file: { name: file.name, mimeType: file.mimeType, buffer } },
      });
      expect(resp.ok(), await apiError("Upload to the hub", resp)).toBeTruthy();
      return await resp.json();
    }
    expect(link.upload_url, "one way to upload is offered, not two").toBe("");
    const prepared = await anyone.post(new URL(link.prepare_url).pathname, { data: { name: file.name, size: buffer.length } });
    expect(prepared.ok(), await apiError("Prepare the upload", prepared)).toBeTruthy();
    const put = await anyone.put((await prepared.json()).put_url, { data: buffer });
    expect(put.status(), "the storage takes the file").toBe(200);
    const completed = await anyone.post(new URL(link.complete_url).pathname);
    expect(completed.ok(), await apiError("Complete the upload", completed)).toBeTruthy();
    let status: Record<string, any> = {};
    await expect(async () => {
      const resp = await anyone.get(new URL(link.status_url).pathname);
      expect(resp.ok(), await apiError("Upload status", resp)).toBeTruthy();
      status = await resp.json();
      expect(status.state).not.toBe("pending");
    }).toPass({ timeout: 20000 });
    expect(status.state, JSON.stringify(status)).toBe("ready");
    return status;
  } finally {
    await anyone.dispose();
  }
}

// publishPageAPI publishes an interactive page to a task, or replaces the page
// pageId of it, and returns the page's id. It needs a hub with PAGES_BASE_URL.
export async function publishPageAPI(request: APIRequestContext, taskKey: string, html: string, pageId?: string): Promise<string> {
  const args = { task_key: taskKey, title: "Pick one", ...(pageId && { page_id: pageId }) };
  const done = await uploadAPI(request, "page_upload_url", args, { name: "page.html", mimeType: "text/html", body: html });
  return (done.page ?? done).page_id;
}

// modelAddress is where this hub looks for its model, when that is a port of
// this machine that a test can answer on; "" on every other hub.
export const modelAddress = /^http:\/\/127\.0\.0\.1:\d+$/.exec(process.env.ANTHROPIC_BASE_URL ?? "")?.[0] ?? "";

// startModelAPI plays the model for the hub and the waiter until stop: answer
// gets a request and returns the text of the reply. For undefined the request is
// refused: the waiter also asks about other things, such as the inbox. The hub knows one
// address, so tests that play the model at the same time take turns.
export async function startModelAPI(answer: (asked: Record<string, any>) => Promise<string> | undefined): Promise<{ stop: () => Promise<void> }> {
  const server = createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    const text = await answer(JSON.parse(body));
    res.writeHead(text === undefined ? 400 : 200, { "Content-Type": "application/json" });
    res.end(JSON.stringify(text === undefined ? { type: "error", error: { type: "invalid_request_error", message: "not played" } } : {
      id: "msg_test", type: "message", role: "assistant", model: "test", content: [{ type: "text", text }],
      stop_reason: "end_turn", stop_sequence: null, usage: { input_tokens: 1, output_tokens: 1 },
    }));
  });
  const listen = () => new Promise<boolean>((resolve, reject) => {
    server.once("error", (e: NodeJS.ErrnoException) => (e.code === "EADDRINUSE" ? resolve(false) : reject(e)));
    server.listen(Number(new URL(modelAddress).port), "127.0.0.1", () => resolve(true));
  });
  test.setTimeout(test.info().timeout + 120_000); // the turn of another test
  await expect.poll(listen, { message: "another test plays the model", timeout: 120_000 }).toBe(true);
  return {
    stop: () => new Promise((resolve) => {
      server.close(() => resolve());
      server.closeAllConnections(); // a reply that a failed test never gave
    }),
  };
}

// ownAddress sends a request from an address of its own, as the proxy does in production.
// The hub takes 30 new machines in ten minutes from one address, and the suite makes more.
export const ownAddress = () => ({ "X-Real-IP": `10.${[0, 0, 0].map(() => Math.floor(Math.random() * 256)).join(".")}` });

// pairMachineAPI pairs a machine and returns its id. With modes it reports once
// that it can do only those runs; it never takes one. report is what else it says
// about itself, such as its logins and run folders.
export async function pairMachineAPI(request: APIRequestContext, name: string, modes?: string[], report?: object): Promise<string> {
  return (await pairRunnerAPI(request, name, modes, report)).id;
}

// pairRunnerAPI is pairMachineAPI with the machine's token, for a test that
// takes runs the way a runner does.
export async function pairRunnerAPI(request: APIRequestContext, name: string, modes?: string[], report?: object): Promise<{ id: string; token: string }> {
  const asked = await request.post("/api/runner/pair", { headers: ownAddress(), data: { name, host: name } });
  expect(asked.ok(), await apiError("Ask to pair", asked)).toBeTruthy();
  const { code, secret } = await asked.json();
  const decided = await request.post("/settings/runners/decide", { form: { code, approve: "true" } });
  expect(decided.ok(), await apiError("Approve pairing", decided)).toBeTruthy();
  const polled = await request.post("/api/runner/pair/poll", { data: { secret } });
  const { runnerID, token } = await polled.json();
  // A refusal, such as the machine limit of the plan, is only in the panel.
  expect(runnerID, `${name} was not paired: ${/role="alert"[^>]*>([^<]*)/.exec(await decided.text())?.[1] ?? "see Settings → Runners"}`).toBeTruthy();
  if (modes || report) {
    const hello = await request.post("/api/runner/v1/hello", { headers: { Authorization: `Bearer ${token}` }, data: { version: "test", modes, ...report } });
    expect(hello.ok(), await apiError("Hello", hello)).toBeTruthy();
  }
  return { id: runnerID, token };
}

export async function revokeMachineAPI(request: APIRequestContext, id: string): Promise<void> {
  const resp = await request.post(`/settings/runners/${id}/revoke`);
  expect(resp.ok(), await apiError("Revoke machine", resp)).toBeTruthy();
}

// pageEvents lists every body event that a live part of the page listens to,
// read from its hx-trigger attributes, so a new panel is covered by itself. The
// names that app.js fires after any change are always among them.
async function pageEvents(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const names = new Set(["task-changed", "gtd-changed"]);
    const id = /\/tasks\/([0-9a-f]{24})/.exec(location.pathname)?.[1];
    if (id) names.add(`task-changed-${id}`).add(`agent-activity-${id}`);
    for (const el of document.querySelectorAll("[hx-trigger]")) {
      for (const part of el.getAttribute("hx-trigger")!.split(",")) {
        const [name, ...rest] = part.trim().split(/\s+/);
        if (name && rest.includes("from:body")) names.add(name);
      }
    }
    return [...names];
  });
}

type Pushed = { held: number; sent: number; refreshed: number; failed: string[] };

// pushAll fires every event the page listens to and gives the live parts two
// seconds to refresh, on a busy machine up to ten until the first answer. Each part
// must either hold the push or get its answer: a page where nothing refreshed would
// prove nothing.
// With still, the page has no live part of its own today; the events are fired all the same.
export async function pushAll(page: Page, still = false): Promise<void> {
  const events = await pageEvents(page);
  const got = await page.evaluate(async (names) => {
    const got: Pushed = { held: 0, sent: 0, refreshed: 0, failed: [] };
    // On window, so after the guards of the page have had their say.
    window.addEventListener("htmx:confirm", (e) => void (e.defaultPrevented ? got.held++ : got.sent++));
    window.addEventListener("htmx:afterRequest", (e) => {
      const d = (e as CustomEvent).detail;
      if (d.successful) got.refreshed++;
      else got.failed.push(d.pathInfo?.requestPath ?? "?");
    });
    for (const name of names) document.body.dispatchEvent(new CustomEvent(name));
    const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
    await wait(2000);
    for (let i = 0; got.sent && !got.refreshed && !got.failed.length && i < 80; i++) await wait(100);
    return got;
  }, events);
  expect(got.failed, "refreshes that failed").toEqual([]);
  if (!still) expect(got.held + got.sent, `no part of the page listens to ${events.join(", ")}`).toBeGreaterThan(0);
  if (got.sent) expect(got.refreshed, `${got.sent} refreshes were asked for, none was answered`).toBeGreaterThan(0);
}

// expectPushKeepsCursor checks rule 29 of the ui-review skill for each control
// (a selector) of the page at url: somebody works in it, every push the page
// listens to arrives, and the control still has the focus, its value and its
// place on the screen. Text fields are typed in, a select gets its last option,
// anything else is only focused. With replaced, the refresh must have put a new
// element in place of the control. With open, that step shows the control first
// (an editor behind a button). It also checks that a fresh page does not take
// the focus by itself. A page that is only a form may start in its first field:
// start names it. With still, see pushAll.
export async function expectPushKeepsCursor(
  page: Page,
  url: string,
  controls: string[],
  opts?: { replaced?: boolean; start?: string; still?: boolean; open?: (page: Page) => Promise<void> }
): Promise<void> {
  for (const selector of controls) {
    // A clean page each time: text left in one field also holds its guard.
    await page.goto(url);
    const control = page.locator(selector).first();
    if (!opts?.open) await expect(control, selector).toBeVisible();
    await page.waitForTimeout(1000); // the parts that load after the page
    await expect(page.locator(opts?.start ?? "body"), `${url}: where a fresh page has the focus`).toBeFocused();
    if (opts?.open) {
      await opts.open(page);
      await expect(control, selector).toBeVisible();
    }

    const kind = await control.evaluate((el) =>
      el.matches("select") ? "select" : el.matches("textarea, input:not([type=checkbox], [type=radio], [type=button], [type=submit])") ? "text" : "other"
    );
    if (kind === "text") {
      await control.click();
      await control.pressSequentially("half a sentence");
    } else {
      await control.focus();
    }
    if (kind === "select") {
      // Without a change event: that could save the choice.
      await control.evaluate((el: HTMLSelectElement) => void (el.selectedIndex = el.options.length - 1));
    }
    const value = kind === "other" ? "" : await control.inputValue();
    const top = () => control.evaluate((el) => Math.round(el.getBoundingClientRect().top));
    const before = await top();
    await control.evaluate((el) => el.setAttribute("data-before-push", ""));

    await pushAll(page, opts?.still);

    if (opts?.replaced) await expect(control, `${selector} was not refreshed`).not.toHaveAttribute("data-before-push");
    await expect(control, `${selector} lost the focus after a push`).toBeFocused();
    if (kind !== "other") await expect(control, `${selector} lost its value after a push`).toHaveValue(value);
    expect(Math.abs((await top()) - before), `${selector} moved on the screen after a push`).toBeLessThanOrEqual(2);
  }
}

export type Theme = "light" | "dark";

// inTheme shows the page in a theme while look runs, and fails if the page left
// it meanwhile. The choice is in the cookie: static/js/theme.js reads it again
// after every htmx swap, so a class that is only toggled is gone after the next
// push. window.setTheme would also change the profile of the user, who may be
// shared with other tests.
export async function inTheme<T>(page: Page, theme: Theme, look: () => Promise<T>): Promise<T> {
  await page.evaluate(async (t) => {
    document.cookie = `theme=${t}; path=/; samesite=lax`;
    document.documentElement.classList.toggle("dark", t === "dark");
    // The colours of buttons change over a moment: wait, or they are half way.
    // Not those in a closed <details>: Chromium never ends a transition nobody sees.
    const seen = document.getAnimations().filter((a) => a instanceof CSSTransition && (a.effect as KeyframeEffect).target?.checkVisibility());
    await Promise.allSettled(seen.map((a) => a.finished));
  }, theme);
  // A push may replace a live card while its picture is taken: then take it again.
  const seen = await look().catch((e: Error) => {
    if (!e.message.includes("not attached to the DOM")) throw e;
    return look();
  });
  expect(await page.evaluate(() => (document.documentElement.classList.contains("dark") ? "dark" : "light")), "the theme of the page").toBe(theme);
  return seen;
}
