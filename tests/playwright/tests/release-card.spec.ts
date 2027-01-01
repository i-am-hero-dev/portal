// covers: internal/release/views/card* internal/release/views/approve* internal/release/views/pull* internal/apps/assets/css
import { readFileSync } from "fs";
import path from "path";
import type { Locator } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, sendHookAPI, uniqueName } from "./helpers";

// A new user, so nothing is shared with other tests.
test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 390, height: 844 }, hasTouch: true });

// The card as the server draws it (internal/release/handlers/card_page_test.go):
// this hub reads no GitHub, so its own card has no commits to approve.
const card = readFileSync(path.join(__dirname, "fixtures/release-card.html"), "utf8");

const top = (el: Locator) => el.evaluate((e) => Math.round(e.getBoundingClientRect().top));

test("a commit can be approved on the phone while agents work", async ({ page }) => {
  test.setTimeout(120000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${uniqueName("rel").toLowerCase()}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Release"));
  const tasks = [];
  for (const title of ["Ship the parser", "Read the prices", "Count the rows", "Write the notes"]) tasks.push(await createTaskAPI(request, project, title));
  const agent = `codex-${uniqueName("a")}`;
  await sendHookAPI(request, { session_id: agent, hook_event_name: "UserPromptSubmit", cwd: "/work/acme", _iamhero: { session_name: "builder", start_dir: "/work/acme" } });
  await page.goto(`/projects/${project}/settings/orchestrator`);
  await page.locator("#orch-on").check();
  await page.locator("#orch-goal").fill(tasks[0].key);
  await page.locator("#orch-daily").fill("5");
  await page.locator("#orchestrator-form").getByRole("button", { name: /save/i }).click();
  await expect(page.locator("#orchestrator-form")).toContainText("Saved");

  let drawn = 0;
  await page.route(`**/projects/${project}/release`, (route) => {
    drawn++;
    return route.fulfill({ contentType: "text/html; charset=utf-8", body: card.replaceAll("PROJECT", project) });
  });
  await page.goto(`/projects/${project}`);
  const fold = page.locator("#project-release details", { has: page.locator("#release-mark") });
  const commit = page.locator("#release-mark-sha"), reason = page.locator("#release-mark-reason");
  await page.locator("#release-mark").tap();
  await expect(fold).toHaveAttribute("open");
  await fold.evaluate((el) => el.scrollIntoView({ block: "center" }));
  await page.waitForTimeout(1000); // the parts that load after the page
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  const loaded = drawn;

  // Nothing is chosen or typed yet: only the open fold says that somebody is here.
  const rows = page.locator("#project-orchestrator").getByRole("list", { name: "who has a task in this project" }).getByRole("listitem");
  const push = async (task: { key: string }, n: number) => {
    const [place, height] = [await top(fold), await page.locator("#project-orchestrator").evaluate((e) => e.getBoundingClientRect().height)];
    await callToolAPI(request, "claim_task", { task_key: task.key, session_id: agent });
    await page.evaluate((id) => ["gtd-changed", "release-changed", `release-changed-${id}`].forEach((name) => document.body.dispatchEvent(new CustomEvent(name))), project);
    await expect(rows).toHaveCount(n);
    expect(await page.locator("#project-orchestrator").evaluate((e) => e.getBoundingClientRect().height), "the card above grew").toBeGreaterThan(height);
    await page.waitForTimeout(2500); // the card wakes on gtd-changed 2 s later
    await expect(fold).toHaveAttribute("open");
    expect(Math.abs((await top(fold)) - place), "the fold moved on the screen").toBeLessThanOrEqual(2);
  };
  await push(tasks[0], 1);
  await push(tasks[1], 2);

  await commit.selectOption({ index: 1 });
  const sha = await commit.inputValue();
  await reason.fill("only production can show it");
  await push(tasks[2], 3);
  await push(tasks[3], 4);
  for (let i = 0; i < 5; i++) {
    await page.evaluate(() => ["gtd-changed", "release-changed"].forEach((name) => document.body.dispatchEvent(new CustomEvent(name))));
    await page.waitForTimeout(300);
  }
  await page.waitForTimeout(2500);
  await expect(fold).toHaveAttribute("open");
  await expect(commit).toHaveValue(sha);
  await expect(reason).toHaveValue("only production can show it");
  expect(drawn, "the card waits while the fold is open").toBe(loaded);

  // Closed again, the card asks for what it missed.
  await reason.fill("");
  await commit.selectOption({ index: 0 });
  await page.locator("#release-mark").tap();
  await expect.poll(() => drawn).toBeGreaterThan(loaded);
});
