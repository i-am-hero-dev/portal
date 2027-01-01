// covers: internal/orchestrator/views internal/apitoken/views
import { expect, test } from "./user";
import { createProjectAPI, createTaskAPI, inTheme, sendHookAPI, uniqueName } from "./helpers";

// The owner makes a key for the session they manage the project with; it changes
// the orchestrator over MCP, and the card says so. A new user, so nothing is
// shared with other tests.
test.use({ storageState: { cookies: [], origins: [] } });

test("a project manager key changes the orchestrator over MCP, and the card says who did", async ({ page }, info) => {
  test.setTimeout(120000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${uniqueName("pm").toLowerCase()}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Managed"));
  const goal = await createTaskAPI(request, project, "Ship the parser");
  const project_key = goal.key.split("-")[0];
  const [builder, checker, me] = ["b", "c", "m"].map((n) => `codex-${uniqueName(n)}`);
  expect((await request.post(`/projects/${project}/agent-routes`, { form: { kind: "cwd_prefix", pattern: "/work/acme" } })).ok()).toBe(true);
  for (const [session_id, session_name] of [[builder, "parser builder"], [checker, "price checker"]])
    await sendHookAPI(request, { session_id, hook_event_name: "UserPromptSubmit", cwd: "/work/acme", _iamhero: { session_name, start_dir: "/work/acme" } });
  await sendHookAPI(request, { session_id: me, hook_event_name: "UserPromptSubmit", cwd: "/work/office", _iamhero: { session_name: "manager", start_dir: "/work/office" } });
  await page.goto(`/projects/${project}/settings/orchestrator`);
  await page.locator("#orch-on").check();
  await page.locator("#orch-goal").fill(goal.key);
  await page.locator("#orch-daily").fill("5");
  await page.getByLabel("parser builder").selectOption({ label: "gets tasks" });
  await page.locator("#orchestrator-form").getByRole("button", { name: /save/i }).click();
  await expect(page.locator("#orchestrator-form")).toContainText("Saved");

  // The form: a role takes the place of the access list.
  await page.goto("/settings/tokens");
  const access = page.getByRole("group", { name: "access" });
  await expect(access).toBeVisible();
  const makeKey = async (role: string): Promise<string> => {
    await page.locator("#token-name").fill(`${role} key`);
    await page.getByRole("radio", { name: role }).check();
    await expect(access).toBeHidden();
    await page.getByRole("button", { name: "Create token" }).click();
    const row = page.locator("#tokens-list li", { hasText: `${role} key` });
    await expect(row.locator(".t-chip", { hasText: role })).toBeVisible();
    return (await page.getByTestId("new-token").textContent())!.trim();
  };
  await page.getByRole("radio", { name: "Project manager" }).check();
  for (const width of [1280, 768, 375]) for (const theme of ["dark", "light"] as const) {
    await page.setViewportSize({ width, height: 1200 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
    await info.attach(`roles-${width}-${theme}`, { body: await inTheme(page, theme, () => page.locator("#tokens-panel").screenshot()), contentType: "image/png" });
  }
  const box = await page.locator("label", { has: page.locator("#token-role-executor") }).boundingBox();
  expect(box!.height, "a finger hits it").toBeGreaterThanOrEqual(44);
  await page.getByRole("button", { name: "Help: the roles of a key" }).click();
  const help = page.locator("#help-key-roles");
  await expect(help).toContainText("Finance: speaks for the money");
  await info.attach("help-375", { body: await help.screenshot(), contentType: "image/png" });
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 1280, height: 1200 });
  const executor = await makeKey("Executor");
  const manager = await makeKey("Project manager");
  await expect(page.locator("#tokens-list")).toContainText("orchestrator:manage");
  await info.attach("keys-1280", { body: await page.locator("#tokens-panel").screenshot(), contentType: "image/png" });

  const call = async (token: string, name: string, args: object) => {
    const r = await request.post("/mcp", {
      headers: { Authorization: `Bearer ${token}`, Accept: "application/json, text/event-stream" },
      data: { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: { project_key, ...args } } },
    });
    const { result } = await r.json();
    return { ok: !result.isError, text: result.content[0].text as string };
  };

  await page.goto(`/projects/${project}`);
  const card = page.locator("#project-orchestrator");
  const changes = card.locator("#orchestrator-changes");
  await expect(changes).toContainText("by a person on the site");
  await expect(card.locator("#orchestrator-hosted")).toHaveText("0 of 2 running now");

  const nobody = await call(manager, "update_orchestrator", { executors: 4, session_id: "nobody" });
  expect(nobody.ok, "the log needs a session iamhero knows").toBe(false);
  const settings = await page.context().newPage(); // open since before the change
  await settings.goto(`/projects/${project}/settings/orchestrator`);
  const saved = await call(manager, "update_orchestrator", { executors: 4, session_id: me, sessions: [{ session_id: builder, use: "reviews" }, { session_id: checker, use: "tasks" }] });
  expect(saved.ok, saved.text).toBe(true);
  const now = JSON.parse((await call(manager, "orchestrator_settings", {})).text);
  expect(now).toMatchObject({ on: true, executors: 4, daily_usd: 5, goal: goal.key });
  expect(Object.fromEntries(now.sessions.map((s: any) => [s.name, s.use]))).toEqual({ "parser builder": "reviews", "price checker": "tasks" });

  // The open card follows by itself.
  await expect(card.locator("#orchestrator-hosted")).toHaveText("0 of 4 running now");
  await expect(changes).toContainText(/live executors 2 → 4; session codex-\S+: tasks → reviews.*by Project manager key · key \w{6} \(codex-\S+\)/s);
  await expect(changes.locator("summary")).toContainText(/settings: \d{4}-.*\(codex-\S+\) · 1 earlier/s);

  // The form from before the change says so and saves nothing.
  await settings.locator("#orchestrator-form").getByRole("button", { name: /save/i }).click();
  await expect(settings.locator(".t-form-error")).toContainText("changed meanwhile and nothing was saved");
  await info.attach("old-form", { body: await settings.locator("#orchestrator-form").screenshot(), contentType: "image/png" });
  await settings.reload();
  await expect(settings.locator("#orch-executors")).toHaveValue("4");
  await settings.close();

  const more = await call(manager, "update_orchestrator", { daily_usd: 6, session_id: me });
  expect(more.ok).toBe(false);
  expect(more.text).toContain("the daily limit can only be lowered here");
  for (const tool of ["orchestrator_settings", "update_orchestrator"]) {
    const no = await call(executor, tool, tool === "update_orchestrator" ? { session_id: me } : {});
    expect(no.ok).toBe(false);
    expect(no.text).toContain("lacks the orchestrator:manage scope");
  }
  const claim = await call(manager, "claim_task", { task_key: goal.key });
  expect(claim.ok, "who manages takes no tasks").toBe(false);

  await changes.locator("summary").click();
  await expect(changes.getByRole("listitem")).toHaveCount(1);
  for (const width of [1280, 768, 375]) for (const theme of ["dark", "light"] as const) {
    await page.setViewportSize({ width, height: 1400 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
    await info.attach(`changes-${width}-${theme}`, { body: await inTheme(page, theme, () => card.screenshot()), contentType: "image/png" });
  }
});
