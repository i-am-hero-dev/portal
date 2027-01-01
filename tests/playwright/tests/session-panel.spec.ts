// covers: internal/agentevent/views/sessions* internal/agentevent/views/board* internal/runner/views/session_l* internal/apps/assets/css
import { randomUUID } from "crypto";
import { readFileSync } from "fs";
import path from "path";
import type { Locator } from "@playwright/test";
import { expect, test } from "./user";
import { createProjectAPI, inTheme, sendHookAPI, uniqueName } from "./helpers";

// The Agent sessions card of the project page, on a phone. A new user, so nothing
// is shared with other tests.
test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 390, height: 844 }, hasTouch: true });

const box = async (el: Locator) => (await el.boundingBox())!;

test("ten sessions and twenty hosted runs fit one screen, a line each", async ({ page }, info) => {
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${uniqueName("pan").toLowerCase()}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Panel"));
  // As the server draws it (internal/agentevent/views/sessions_lines_test.go): a
  // hosted run needs a runner, which this hub does not have.
  const html = readFileSync(path.join(__dirname, "fixtures/agent-sessions.html"), "utf8").replaceAll("PROJECT", project);
  await page.route(`**/projects/${project}/agent-sessions`, (route) => route.fulfill({ contentType: "text/html; charset=utf-8", body: html }));
  await page.goto(`/projects/${project}`);
  const card = page.locator("#agent-sessions"), rows = card.locator(".t-asess:visible");
  await expect(rows).toHaveCount(10);

  for (const [width, most] of [[390, 46], [768, 30], [1440, 30]] as const) {
    await page.setViewportSize({ width, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(width);
    const starts = new Set<number>();
    for (const row of await rows.all()) {
      expect((await box(row)).height, `one line at ${width}`).toBeLessThanOrEqual(most);
      await expect(row).toContainText(/state: active.*Session \d.*DEMO-10\d.*(just now|\d min ago)/s);
      starts.add(Math.round((await box(row.locator("time"))).x));
      const task = row.locator(".t-asess-task");
      expect(await task.evaluate((e) => e.scrollWidth <= e.clientWidth), "the task key is whole").toBe(true);
      expect((await box(row.locator(".t-asess-name"))).width, "the name has the room").toBeGreaterThan(130);
      const middles = await row.locator(":scope > *").evaluateAll((all) => all.map((e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; }));
      expect(Math.max(...middles) - Math.min(...middles), "all on one line").toBeLessThanOrEqual(3);
    }
    expect(starts.size, "the ages stand in one column").toBe(1);
    expect((await box(card)).height, `the card at ${width}`).toBeLessThan(700);
    for (const theme of ["dark", "light"] as const) {
      await info.attach(`panel-${width}-${theme}`, { body: await inTheme(page, theme, () => card.screenshot()), contentType: "image/png" });
    }
  }

  await page.setViewportSize({ width: 390, height: 844 });
  const fold = page.locator("#asess-runs-btn");
  await expect(fold).toHaveText(/hosted runs\s*20\s*· \$5\.00/);
  expect((await box(fold)).height).toBeGreaterThanOrEqual(44);
  await fold.tap();
  await expect(rows).toHaveCount(19);
  await expect(card.getByText("Orchestrator · 12 runs")).toHaveCount(1);
  await info.attach("panel-390-open", { body: await card.screenshot(), contentType: "image/png" });
});

test("a refresh leaves the list where it is read", async ({ page }) => {
  test.setTimeout(120000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${uniqueName("pan").toLowerCase()}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Panel")), dir = `/work/${project}`;
  expect((await request.post(`/projects/${project}/agent-routes`, { form: { kind: "cwd_prefix", pattern: dir, label: "" } })).ok()).toBe(true);
  const ids = Array.from({ length: 15 }, () => randomUUID());
  const works = (id: string, name: string) =>
    sendHookAPI(request, { session_id: id, cwd: dir, hook_event_name: "UserPromptSubmit", prompt: "go", _iamhero: { session_name: name, start_dir: dir } });
  for (const [n, id] of ids.entries()) await works(id, `Session ${n}`);
  await page.goto(`/projects/${project}`);
  const card = page.locator("#agent-sessions"), rows = card.locator(".t-asess:visible");
  await expect(rows).toHaveCount(15);
  await page.waitForTimeout(1500); // the parts that load after the page

  // seen is where the page stands and the first row under the top bar.
  const seen = () =>
    page.evaluate(() => {
      const bar = document.querySelector(".t-top")!.getBoundingClientRect().bottom;
      const row = Array.from(document.querySelectorAll("#agent-sessions .t-asess")).find((r) => r.getBoundingClientRect().top >= bar)!;
      return { row: row.id, top: Math.round(row.getBoundingClientRect().top), scroll: Math.round(scrollY) };
    });
  const scrollTo = (block: ScrollLogicalPosition, id: string) =>
    page.locator(id).evaluate((e, b) => {
      e.scrollIntoView({ block: b });
      scrollBy(0, b === "start" ? -120 : 0);
    }, block);
  const poll = () => page.evaluate(() => document.body.dispatchEvent(new CustomEvent("poll-30s")));
  const refreshed = () => page.waitForResponse((r) => r.url().endsWith("/agent-sessions"));

  // Work goes on in old ones; that alone moves nothing, also with the head of the list in view.
  await scrollTo("start", "#asess-h");
  let before = await seen();
  await works(ids[0], "Session 0");
  await works(ids[6], "Session 6");
  let answer = refreshed();
  await poll();
  await answer;
  await page.waitForTimeout(500);
  expect(await seen(), "the rows keep their order").toEqual(before);

  // Touched a moment ago: the refresh waits.
  await page.locator("#asess-h").tap();
  await works(randomUUID(), "A new one");
  await poll();
  await page.waitForTimeout(2000);
  const held = page.locator("#asess-new");
  await expect(held).toBeHidden();
  expect(await seen()).toEqual(before);
  // It comes when nobody touches the page: the new line waits behind the button.
  await expect(held).toHaveText("+1 new", { timeout: 15000 });
  await expect(page.locator("#asess-count")).toContainText("16");
  await expect(rows).toHaveCount(15);
  expect(await seen(), "the delayed refresh, at the heading").toEqual(before);
  expect((await box(card.locator(".t-h").first())).height, "the header keeps its height").toBeLessThanOrEqual(46);

  // What is known of a line changes in it, also of one that ended.
  await works(ids[3], "Session 3 renamed");
  answer = refreshed();
  await poll();
  await answer;
  await expect(page.locator(`#asess-${ids[3]}`)).toContainText("Session 3 renamed", { timeout: 15000 });
  expect(await seen()).toEqual(before);

  // Mid-list: at once, and after a touch.
  await scrollTo("start", `#asess-${ids[6]}`);
  before = await seen();
  expect(before.scroll).toBeGreaterThan(0);
  await works(randomUUID(), "One more");
  await expect(async () => {
    await poll();
    await expect(held).toHaveText("+2 new", { timeout: 1000 });
  }).toPass({ timeout: 20000 });
  expect(await seen(), "a new session, mid-list").toEqual(before);
  await page.locator(`#asess-${ids[6]} time`).tap();
  await works(randomUUID(), "And one");
  await poll();
  await expect(held).toHaveText("+3 new", { timeout: 15000 });
  expect(await seen(), "the delayed refresh, mid-list").toEqual(before);
  await expect(rows).toHaveCount(15);

  // The button shows them.
  await scrollTo("start", "#asess-h");
  await held.tap();
  await expect(rows).toHaveCount(18);
  await expect(held).toBeHidden();
  await expect(page.locator("#asess-h")).toBeFocused();

  // One that ends stays where it is read, once, also when the fold it goes to is there.
  const end = (id: string) => sendHookAPI(request, { session_id: id, cwd: dir, hook_event_name: "SessionEnd" });
  const onlyOnce = () => card.evaluate((c) => { const all = Array.from(c.querySelectorAll("[id]"), (e) => e.id); return all.length === new Set(all).size; });
  await scrollTo("start", "#asess-h");
  before = await seen();
  for (const id of [ids[2], ids[4]]) {
    await end(id);
    await expect(async () => {
      await poll();
      await expect(held).toHaveText("update", { timeout: 1000 });
    }).toPass({ timeout: 20000 });
    await expect(page.locator(`#asess-${id}`)).toBeVisible();
    expect(await onlyOnce(), "no line stands twice").toBe(true);
    expect(await seen()).toEqual(before);
    if (id === ids[4]) break;
    await held.tap();
    await expect(page.locator("#asess-earlier-btn")).toContainText("1");
    await expect(rows).toHaveCount(17);
    await scrollTo("start", "#asess-h");
    before = await seen();
  }
  await expect(card.getByRole("status")).toHaveText("changed, the list is not updated yet");
  expect((await box(held)).height).toBeGreaterThanOrEqual(44);
  const first = await box(rows.first());
  expect(await page.evaluate(([x, y]) => !!document.elementFromPoint(x, y)?.closest(".t-asess"), [(await box(held)).x + 5, first.y + 2]), "the button takes no tap of the first line").toBe(true);
  await page.setViewportSize({ width: 320, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth), "no sideways scroll").toBe(320);
  await page.setViewportSize({ width: 390, height: 844 });

  // Off the screen the list is drawn anew by itself.
  await page.evaluate(() => scrollTo(0, 0));
  await page.setViewportSize({ width: 390, height: 60 });
  await works(randomUUID(), "Unseen");
  await expect(async () => {
    await poll();
    await expect(card.locator(".t-asess")).toHaveCount(19, { timeout: 1000 });
    await expect(card.locator("#asess-earlier .t-asess")).toHaveCount(2, { timeout: 1000 });
  }).toPass({ timeout: 20000 });
});
