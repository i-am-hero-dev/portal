// covers: internal/orchestrator/views
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, inTheme, sendHookAPI, uniqueName } from "./helpers";

// Who has which task, on the orchestrator card. A new user, so nothing is
// shared with other tests.
test.use({ storageState: { cookies: [], origins: [] } });

test("the orchestrator card says who has which task, by the names of the sessions", async ({ page }, info) => {
  test.setTimeout(120000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${uniqueName("held").toLowerCase()}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Held"));
  const goal = await createTaskAPI(request, project, "Ship the parser");
  const long = "The import stops on a file with an empty last line, says nothing about it and leaves half of the prices as they were before";
  const working = await createTaskAPI(request, project, long);
  const next = await createTaskAPI(request, project, "Write the release notes");
  const checked = await createTaskAPI(request, project, "Count the prices that were skipped");
  const later = await createTaskAPI(request, project, "Read files over 2 GB");
  const builder = `codex-${uniqueName("b")}`, checker = `codex-${uniqueName("c")}`;
  const known = (session_id: string, session_name: string) =>
    sendHookAPI(request, { session_id, hook_event_name: "UserPromptSubmit", cwd: "/work/acme", _iamhero: { session_name, start_dir: "/work/acme" } });
  expect((await request.post(`/projects/${project}/agent-routes`, { form: { kind: "cwd_prefix", pattern: "/work/acme" } })).ok()).toBe(true);
  await known(builder, "parser builder");
  await known(checker, "price checker");
  // Its channel is connected, so a task can be handed to it.
  expect((await request.get(`/api/v1/agent-messages?session_id=${builder}&via=channel`)).ok()).toBe(true);
  for (const status of ["in_progress", "review"]) await callToolAPI(request, "update_task", { task_key: checked.key, status });
  // Only a commit that a report names is work of the task.
  await callToolAPI(request, "report_progress", { task_key: checked.key, summary: "counted", commits: [{ sha: "a".repeat(40) }] });
  await callToolAPI(request, "report_progress", { task_key: checked.key, summary: "Counted.", commits: [{ sha: "a".repeat(40) }] });
  await callToolAPI(request, "start_review", { task_key: checked.key, sha: "a".repeat(40), reviewer: "Checker", session_id: checker });
  await callToolAPI(request, "claim_task", { task_key: working.key, session_id: builder });
  await callToolAPI(request, "assign_task", { task_key: next.key, session_id: builder, text: "After the parser." });

  await page.goto(`/projects/${project}/settings/orchestrator`);
  await page.locator("#orch-on").check();
  await page.locator("#orch-goal").fill(goal.key);
  await page.locator("#orch-daily").fill("5");
  await page.getByLabel("parser builder").selectOption({ label: "gets tasks" });
  await page.getByLabel("price checker").selectOption({ label: "only reviews" });
  await page.locator("#orchestrator-form").getByRole("button", { name: /save/i }).click();
  await expect(page.locator("#orchestrator-form")).toContainText("Saved");

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/projects/${project}`);
  const card = page.locator("#project-orchestrator");
  const rows = card.getByRole("list", { name: "who has a task in this project" }).getByRole("listitem");
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0)).toContainText(new RegExp(`in progress\\s*${working.key}`));
  await expect(rows.nth(0)).toContainText(/claimed by\s+◆ parser builder.*just now/s);
  await expect(rows.nth(1)).toContainText(/review.*reviewed by\s+◆ price checker/s);
  await expect(rows.nth(2)).toContainText(/todo.*handed to\s+◆ parser builder.*just now/s);
  await expect(card.getByRole("list", { name: "who has a task in this project" })).not.toContainText(/key |session /);
  await expect(card.locator("#orchestrator-today")).toContainText("0.00 of 5.00 USD spent, 0%");
  await expect(card.getByRole("meter", { name: "Spent today" })).toHaveAttribute("aria-valuenow", "0");

  await expect(card.locator("#orchestrator-hosted")).toHaveText("0 of 2 running now");
  await expect(card.locator("#orchestrator-sessions")).toHaveText("1 of 1 have a task here");
  await expect(card.locator("#orchestrator-reviewers")).toHaveText("1 of 1 are reviewing here");

  // The open card follows, and the task that changes hands moves to its place.
  await callToolAPI(request, "claim_task", { task_key: later.key, session_id: checker });
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toContainText(later.key);

  for (const width of [1280, 768, 375]) for (const theme of ["dark", "light"] as const) {
    // High enough for the whole card: a sticky bar would cover it in the picture.
    await page.setViewportSize({ width, height: 1400 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
    await info.attach(`work-${width}-${theme}`, { body: await inTheme(page, theme, () => card.screenshot()), contentType: "image/png" });
    const title = (n: number) => rows.nth(n).getByText(n === 1 ? long : /Read files|Count the|Write the/).boundingBox();
    // The live card may be replaced while it is measured: then there is no box.
    await expect(async () => {
      const [first, second] = [await title(0), await title(1)];
      expect(first!.x, "the titles start in one column").toBeCloseTo(second!.x, 0);
      expect(second!.width, "the title has the room").toBeGreaterThan(width === 375 ? 280 : 450);
    }).toPass({ timeout: 10000 });
  }
  await expect(async () => {
    expect((await rows.nth(0).getByRole("link").boundingBox())!.height).toBeGreaterThanOrEqual(44);
  }).toPass({ timeout: 10000 });

  await card.getByRole("button", { name: "How it works" }).click();
  await expect(page.locator("#project-orchestrator-help")).toBeVisible();
  await page.keyboard.press("Escape");
  await rows.nth(1).getByRole("link", { name: working.key }).click();
  await expect(page).toHaveURL(new RegExp(`/tasks/${working.id}$`));
});
