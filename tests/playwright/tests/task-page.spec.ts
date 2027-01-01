// covers: internal/task/views internal/reminder/views internal/shared/views/components static/js/app.js static/js/handlers.js internal/apps/assets/css
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { expect, test } from "./user";
import { askQuestionAPI, callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, inTheme, sendHookAPI, uniqueName } from "./helpers";

// openTask opens a task page and waits for the panels that load after it.
async function openTask(page: Page, id: string): Promise<void> {
  await page.goto(`/tasks/${id}`);
  await page.waitForTimeout(1000);
}

// contrast is the WCAG ratio of an element's text to the colour behind it. The
// theme is switched on the page, so no reload is needed.
async function contrast(page: Page, selector: string, theme: "light" | "dark"): Promise<{ color: string; ratio: number }> {
  return inTheme(page, theme, () => page.locator(selector).first().evaluate((el) => {
    const rgb = (c: string) => (c.match(/[\d.]+/g) ?? []).map(Number);
    const lum = (c: number[]) => {
      const [r, g, b] = c.map((v) => (v / 255 <= 0.03928 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    let back: Element | null = el;
    // The nearest solid background; the page has no half-transparent ones here.
    while (back && /, 0\)$|transparent/.test(getComputedStyle(back).backgroundColor)) back = back.parentElement;
    const color = getComputedStyle(el).color;
    const pair = [lum(rgb(color)), lum(rgb(back ? getComputedStyle(back).backgroundColor : "rgb(255, 255, 255)"))];
    return { color, ratio: (Math.max(...pair) + 0.05) / (Math.min(...pair) + 0.05) };
  }));
}

const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

test.describe("Task page", () => {
  let projectId = "";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Pge"));
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("a task link in the description opens that task, not a page inside the page", async ({ page, request }) => {
    const other = await createTaskAPI(request, projectId, "OtherTask");
    const { id } = await createTaskAPI(request, projectId, "LinkTask", { description: `See ${other.key} first.` });
    await openTask(page, id);
    await page.locator("#task-desc").getByRole("link", { name: other.key }).click();
    await expect(page.locator("h1")).toHaveText("OtherTask");
    await expect(page.locator(".t-top")).toHaveCount(1);
  });

  test("a long address in the title and a long code line in a comment do not widen the page", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, `Open https://shop.example.com/${"checkout-".repeat(14)}`);
    await callToolAPI(request, "comment_task", { task_key: key, body: "```\n" + "a long log line ".repeat(20) + "\n```" });
    for (const width of [390, 1280]) {
      await page.setViewportSize({ width, height: 900 });
      await openTask(page, id);
      await expect(page.locator("#comment-list pre")).toBeVisible();
      expect(await pageWidth(page), `page width at ${width}`).toBeLessThanOrEqual(width);
    }
  });

  test("a fresh page asks for its cards in a few requests", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "FewRequests", { description: "text" });
    await callToolAPI(request, "report_progress", { task_key: key, summary: "half way" });
    await callToolAPI(request, "comment_task", { task_key: key, body: "a note" });
    const asked: string[] = [];
    page.on("request", (r) => {
      // Only the task's own requests: the sidebar and the top bar ask for theirs on every page.
      const { pathname } = new URL(r.url());
      if (["xhr", "fetch"].includes(r.resourceType()) && pathname.startsWith(`/tasks/${id}/`)) asked.push(pathname);
    });
    await openTask(page, id);
    // Every card is there, each with a route of its own for later pushes.
    for (const card of ["delivery", "tags", "spend", "checks", "source", "live", "scenarios", "report", "links"]) {
      await expect(page.locator(`#task-${card}`)).toHaveAttribute("hx-get", `/tasks/${id}/${card}`);
    }
    await expect(page.locator("[data-part-empty]")).toHaveCount(0);
    await expect(page.locator("#task-report")).toContainText("half way");
    await expect(page.locator("#comment-list")).toContainText("a note");
    await expect(page.locator("#gtd-schedule")).toContainText("due");
    await expect(page.locator("#sched-msgs")).toBeVisible();
    await expect(page.locator("#task-details, #task-panels, #task-schedule")).toHaveCount(0); // the groups are gone
    expect(asked.length, asked.join("\n")).toBeLessThanOrEqual(8);
  });

  test("a report without code links the tasks that cover it", async ({ page, request }, info) => {
    const { id, key } = await createTaskAPI(request, projectId, "Covered", { description: "text" });
    const other = await createTaskAPI(request, projectId, "Covers it", { description: "text" });
    const evidence = "https://example.com/" + "a-long-address-without-a-space".repeat(5);
    const report = (summary: string, covered_by?: object[]) =>
      callToolAPI(request, "report_progress", { task_key: key, summary, covered_by, ...(covered_by && { state: "ready_for_review", no_code: true }) });
    await report("others have it", [{ task_key: other.key, what: "the import <b>and</b> its page", evidence }, { task_key: other.key, what: "the export" }]);
    await openTask(page, id);
    const card = page.locator("#task-report");
    const block = card.locator(".t-blk", { hasText: "covered by" });
    await expect(block).toContainText(`${other.key}: the import <b>and</b> its page`);
    await expect(block.getByRole("link", { name: other.key }).first()).toHaveAttribute("href", `/t/${other.key}`);
    const shots = async (name: string) => {
      for (const width of [1300, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await card.scrollIntoViewIfNeeded();
        await info.attach(`${name}-${width}`, { body: await page.screenshot(), contentType: "image/png" });
        expect(await pageWidth(page), `page width at ${width}`).toBeLessThanOrEqual(width);
      }
    };
    await shots("covered-by");
    await report("a later one");
    await card.getByText("1 earlier report").click();
    await expect(card.locator(".t-older .t-ev")).toContainText(`${other.key}: the export`);
    await shots("covered-by-earlier");
    await card.locator(".t-older").getByRole("link", { name: other.key }).first().click();
    await expect(page).toHaveURL(new RegExp(other.id));
  });

  test("every report keeps its pre-reads, and the help stays open while the card changes", async ({ page, request }, info) => {
    const { id, key } = await createTaskAPI(request, projectId, "PreReads", { description: "text" });
    const report = (summary: string, pre_reads?: object[]) => callToolAPI(request, "report_progress", { task_key: key, summary, pre_reads });
    const read = (model: string, should: number) => ({ model, cost_usd: 1.2, findings: { blocker: 1, should }, fixed: 2, classes: ["lost update", "a kind of finding with a longer name"] });
    await report("nobody said");
    await report("nobody read it", []);
    await report("first hand-over", [read("Sonnet", 2), { model: "Haiku", findings: {}, fixed: 0 }]);
    await report("second hand-over", [read("Fable", 3)]);
    await openTask(page, id);
    const card = page.locator("#task-report");
    await expect(card.locator(".t-blk", { hasText: "pre-read" })).toContainText("Fable, $1.20: 1 blocker, 3 should; fixed 2 of 4");
    await card.getByText("3 earlier reports").click();
    const rows = card.locator(".t-older .t-ev");
    await expect(rows.nth(0)).toContainText("pre-read: Sonnet, $1.20: 1 blocker, 2 should; fixed 2 of 3");
    await expect(rows.nth(0)).toContainText("pre-read: Haiku, cost not known: nothing found");
    await expect(rows.nth(1)).toContainText("pre-read: none");
    await expect(rows.nth(2)).not.toContainText("pre-read");
    const shots = async (name: string) => {
      for (const width of [1300, 390]) {
        await page.setViewportSize({ width, height: 900 });
        for (const dark of [false, true]) {
          await page.evaluate((on) => document.documentElement.classList.toggle("dark", on), dark);
          await card.scrollIntoViewIfNeeded();
          await info.attach(`${name}-${width}-${dark ? "dark" : "light"}`, { body: await page.screenshot(), contentType: "image/png" });
        }
        expect(await pageWidth(page), `page width at ${width}`).toBeLessThanOrEqual(width);
      }
    };
    await shots("pre-reads");

    await card.locator('[data-dialog-open="help-report"]').click();
    const help = page.locator("#help-report");
    await expect(help).toBeVisible();
    await shots("help");
    await report("third hand-over", []);
    await expect(card).toContainText("third hand-over");
    await expect(help).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(help).toBeHidden();
    await expect(card.locator('[data-dialog-open="help-report"]')).toBeFocused();
    // The fold was open before the push and holds one report more now.
    await expect(rows).toHaveCount(4);
    await expect(rows.nth(0)).toBeVisible();
  });

  test("after a lost stream the cards are asked for a few at a time", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "StreamBack", { description: "text" });
    await callToolAPI(request, "report_progress", { task_key: key, summary: "half way" });
    await openTask(page, id);
    await expect(page.locator("#task-report")).toContainText("half way");
    await page.waitForLoadState("networkidle", { timeout: 3000 }).catch(() => undefined); // the live stream may keep it busy
    const asked: string[] = [];
    let now = 0;
    let most = 0;
    let open = () => {};
    const gate = new Promise<void>((done) => { open = done; });
    await page.route(`**/tasks/${id}/**`, async (route) => {
      const { pathname } = new URL(route.request().url());
      // The description asks for this one once it is there; the editor is opened by hand.
      if (/\/(highlights|edit)$/.test(pathname)) return route.continue();
      asked.push(pathname);
      most = Math.max(most, ++now);
      await gate;
      const answer = await route.fetch();
      now--; // before the answer: the next card asks as soon as it is there
      await route.fulfill({ response: answer });
    });
    // The names that app.js sends to the page when the stream is back, all in one moment.
    const back = ["gtd-changed", "task-changed", "run-changed", "task-panel", "spend-changed", "tiers-changed", "release-changed"];
    await page.evaluate((names) => names.forEach((n) => document.body.dispatchEvent(new CustomEvent(n))), back);
    await expect.poll(() => asked.length).toBe(3);
    // While the others wait, the task changes and somebody opens the description.
    const waited = !asked.includes(`/tasks/${id}/inline/desc`);
    await callToolAPI(request, "report_progress", { task_key: key, summary: "nearly there" });
    if (waited) {
      await page.locator("#task-desc-edit").click();
      await page.locator("form#task-desc textarea").fill("typed while the card waits");
    }
    await page.waitForTimeout(1500); // the push of the report is on the page by now
    expect(asked, "nobody passes the first three").toHaveLength(3);
    const first = [...asked];
    open();
    await expect(page.locator("#task-report")).toContainText("nearly there");
    await expect.poll(() => asked.some((a) => a.endsWith("/links")) && now === 0, { timeout: 10_000 }).toBe(true);
    await page.waitForTimeout(1000);
    expect(most, "requests at one time").toBe(3);
    for (const card of ["head", "report", "scenarios", "links", "subtasks"]) {
      expect(asked, card).toContain(`/tasks/${id}/${card}`);
    }
    const twice = asked.filter((a, at) => asked.indexOf(a) !== at);
    expect(twice.filter((a) => !first.includes(a)), "a card that waited asks once").toEqual([]);
    if (waited) await expect(page.locator("form#task-desc textarea")).toHaveValue("typed while the card waits");
  });

  test("a slow card gives its place away after 5 seconds, also when another one answered before", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "SlowCards", { description: "text" });
    await openTask(page, id);
    await page.waitForLoadState("networkidle", { timeout: 3000 }).catch(() => undefined); // the live stream may keep it busy
    await expect(page.locator(".htmx-request"), "the first load is over").toHaveCount(0);
    const left: number[] = []; // when each request left, from the first one
    let start = 0;
    let open = () => {};
    const gate = new Promise<void>((done) => { open = done; });
    await page.route(`**/tasks/${id}/**`, async (route) => {
      if (/\/(highlights|edit)$/.test(new URL(route.request().url()).pathname)) return route.continue();
      start = start || Date.now();
      left.push(Date.now() - start);
      // The third answers after 3.6 s, the others not before the end of the test.
      await (left.length === 3 ? new Promise((done) => setTimeout(done, 3600)) : gate);
      await route.continue();
    });
    await page.evaluate(() => ["gtd-changed", "task-changed"].forEach((n) => document.body.dispatchEvent(new CustomEvent(n))));
    await expect.poll(() => left.length, { timeout: 12_000 }).toBeGreaterThanOrEqual(6);
    const seen = `left at ${left.join(", ")} ms`;
    expect(left[2], seen).toBeLessThan(1000);
    expect(left[3], seen).toBeGreaterThanOrEqual(3500);
    expect(left[4], seen).toBeGreaterThanOrEqual(4500);
    expect(left[5], `${seen}: the first two are slow after 5 s, not 5 s after the third answered`).toBeLessThan(7000);
    open();
    await page.unrouteAll({ behavior: "ignoreErrors" });
  });

  test("a card that fails is asked for alone, a group that fails can be retried", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "FailedGroup");
    let fail = true;
    await page.route(`**/tasks/${id}/parts/panels`, (route) => (fail ? route.fulfill({ status: 503, body: "" }) : route.continue()));
    await openTask(page, id);
    const line = page.locator("#task-panels .t-form-error");
    await expect(line).toContainText("Couldn't load the report, scenarios, links and files: ");
    await expect(page.locator("#task-questions")).toHaveAttribute("hx-get", `/tasks/${id}/questions`); // not a part of the group
    await expect(page.locator("#task-tags")).toContainText("tags"); // the other group is there
    fail = false;
    await line.getByRole("button", { name: "RETRY" }).click();
    await expect(page.locator("#links-h")).toHaveText("Links");
    await expect(page.locator("#scenarios-h")).toHaveText("Scenarios");
    await expect(page.locator("#task-panels")).toHaveCount(0);
  });

  for (const status of [429, 503]) {
    test(`cards that failed to load (${status}) come with the next push`, async ({ page, request }) => {
      test.slow();
      // The test is about the cards coming back, not how fast: a hub on a busy
      // machine has taken 7 s to answer, longer than expect waits by itself.
      const patient = { timeout: 30_000 };
      const { id, key } = await createTaskAPI(request, projectId, "FailedCards");
      const other = await createTaskAPI(request, projectId, "OtherTask");
      let fail = true;
      let asked = 0;
      await page.route(`**/tasks/${id}/**`, (route) => {
        asked++;
        const headers = status === 429 ? { "X-Error": `rate limit reached: try again in ${100 - asked} seconds` } : undefined;
        return fail ? route.fulfill({ status, headers, body: "" }) : route.continue();
      });
      const live = page.waitForResponse("**/events/stream?*");
      await openTask(page, id);
      await live;
      const link = (n: number, task = key) =>
        callToolAPI(request, "add_link", { task_key: task, url: `https://example.com/${n}`, title: `Link ${n}` });
      const retry = page.locator("#task-panels").getByRole("button", { name: "RETRY" });
      const lines = page.locator(".t-form-error");
      await expect(retry).toBeVisible();
      await expect(lines).toHaveCount(await page.locator("[data-lazy-retry]").count());

      // It fails again: nothing moves, the focus stays, and the line is not said twice.
      await retry.focus();
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.evaluate(() => {
        const line = document.querySelector("#task-panels .t-form-error")!;
        new MutationObserver(() => document.body.setAttribute("data-said-again", "")).observe(line, { childList: true });
      });
      const before = asked;
      await link(1);
      await expect.poll(() => asked, patient).toBeGreaterThan(before);
      await page.waitForTimeout(1500);
      await expect(retry).toBeFocused();
      expect(await page.evaluate(() => window.scrollY)).toBe(0);
      await expect(page.locator("body")).not.toHaveAttribute("data-said-again");

      // A change of another task is not about these cards.
      const quiet = asked;
      await link(2, other.key);
      await page.waitForTimeout(1500);
      expect(asked).toBe(quiet);

      fail = false;
      await link(3);
      await expect.poll(() => asked, { ...patient, message: "the push asks for the cards again" }).toBeGreaterThan(quiet);
      await expect(page.locator("#task-links")).toContainText("Link 3", patient);
      await expect(page.locator("#comment-list")).toBeAttached(patient);
      await expect(lines).toHaveCount(0, patient);
      await link(4);
      await expect(page.locator("#task-links")).toContainText("Link 4", patient); // it is a live card again
    });
  }

  test("a failed card that comes back does not move the field somebody types in, and no push is lost", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "TypingMeanwhile");
    let answer = "fail";
    let asked = 0;
    let free: () => void = () => undefined;
    await page.route(`**/tasks/${id}/parts/details`, async (route) => {
      asked++;
      if (answer === "ok") return route.continue();
      if (answer === "slow") await new Promise<void>((r) => (free = r));
      return route.fulfill({ status: 503, body: "" });
    });
    const live = page.waitForResponse("**/events/stream?*");
    await openTask(page, id);
    await live;
    const link = (n: number) => callToolAPI(request, "add_link", { task_key: key, url: `https://example.com/${n}`, title: `Link ${n}` });
    await expect(page.locator("#task-details").getByRole("button", { name: "RETRY" })).toBeVisible();
    const box = page.locator("#task-tabs textarea").first();
    await box.fill("half a sentence");
    // A push comes while the block is being asked for: it is asked for once more after that answer.
    answer = "slow";
    await link(1);
    await expect.poll(() => asked).toBe(2);
    await link(2);
    await expect(page.locator("#task-links")).toContainText("Link 2");
    await page.waitForTimeout(1000);
    const top = (await box.boundingBox())!.y;
    answer = "ok";
    free();
    await expect(page.locator("#task-tags")).toContainText("tags");
    await expect(page.locator("#task-details")).toHaveCount(0);
    await expect(box).toBeFocused();
    await expect(box).toHaveValue("half a sentence");
    expect(Math.abs((await box.boundingBox())!.y - top)).toBeLessThan(2);
  });

  test("a push while a failed group is asked for again reaches its cards", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "LateGroup");
    let answer = "fail";
    let free: () => void = () => undefined;
    let read: () => void = () => undefined;
    const old = new Promise<void>((r) => (read = r));
    await page.route(`**/tasks/${id}/parts/panels`, async (route) => {
      if (answer === "fail") return route.fulfill({ status: 503, body: "" });
      const response = await route.fetch(); // read before the next change
      read();
      await new Promise<void>((r) => (free = r));
      return route.fulfill({ response });
    });
    const live = page.waitForResponse("**/events/stream?*");
    await openTask(page, id);
    await live;
    const link = (n: number) => callToolAPI(request, "add_link", { task_key: key, url: `https://example.com/${n}`, title: `Link ${n}` });
    await expect(page.locator("#task-panels").getByRole("button", { name: "RETRY" })).toBeVisible();
    answer = "slow";
    await link(1);
    await old;
    await link(2);
    await page.waitForTimeout(1200); // the push is there within 700 ms
    free();
    await expect(page.locator("#task-links")).toContainText("Link 2");
  });

  test("a card that comes back leaves the page alone while somebody types in the sheet", async ({ page, request }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const { id, key } = await createTaskAPI(request, projectId, "TypingInSheet", { description: "a line\n\n".repeat(40) });
    let fail = true;
    await page.route(`**/tasks/${id}/questions`, (route) => (fail ? route.fulfill({ status: 503, body: "" }) : route.continue()));
    const live = page.waitForResponse("**/events/stream?*");
    await openTask(page, id);
    await live;
    await expect(page.locator("#task-questions").getByRole("button", { name: "RETRY" })).toBeVisible();
    await page.locator("#gtd-schedule").getByRole("button", { name: /edit/i }).first().click();
    await page.locator("#gtd-defer-reason").focus();
    await page.evaluate(() => window.scrollTo(0, 250));
    fail = false;
    await callToolAPI(request, "comment_task", { task_key: key, body: "a note" });
    await callToolAPI(request, "add_link", { task_key: key, url: "https://example.com/1", title: "Link 1" });
    await expect(page.locator("#task-questions .t-form-error")).toHaveCount(0);
    await page.waitForTimeout(300);
    expect(await page.evaluate(() => window.scrollY)).toBe(250);
  });

  test("a tab that fails keeps the RETRY of the block that failed before", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "FailedTab");
    let asked = 0;
    await page.route(`**/tasks/${id}/tab/**`, (route) => {
      asked++;
      return route.fulfill({ status: 503, body: "" });
    });
    const live = page.waitForResponse("**/events/stream?*");
    await openTask(page, id);
    await live;
    const retry = page.locator("#task-tabs").getByRole("button", { name: "RETRY" });
    await expect(retry).toBeVisible();
    await page.locator("#task-tabs").getByText("history", { exact: false }).first().click();
    await expect(page.locator("#task-tabs .t-form-error")).toHaveCount(2);
    const before = asked;
    await callToolAPI(request, "add_link", { task_key: key, url: "https://example.com/1", title: "Link 1" });
    await expect.poll(() => asked).toBeGreaterThan(before);
    await page.waitForTimeout(300);
    await expect(page.locator("#task-tabs .t-form-error")).toHaveCount(2);
    await expect(retry).toHaveCount(1);
  });

  test("a schedule that cannot be loaded does not say that it is loading", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "FailedSchedule");
    let fail = true;
    await page.route(`**/tasks/${id}/parts/schedule`, (route) => (fail ? route.fulfill({ status: 503, body: "" }) : route.continue()));
    await openTask(page, id);
    const line = page.locator("#task-schedule .t-form-error");
    await expect(line).toContainText("Couldn't load the schedule and scheduled messages: ");
    await expect(page.getByText("loading schedule…")).toBeHidden();
    fail = false;
    await line.getByRole("button", { name: "RETRY" }).click();
    await expect(page.locator("#gtd-schedule")).toContainText("due");
  });

  for (const way of ["a link", "Back"]) {
    test(`cards that come late do not get into the next task, opened by ${way}`, async ({ page, request }) => {
      const first = await createTaskAPI(request, projectId, "FirstTask");
      const second = await createTaskAPI(request, projectId, "SecondTask", { description: `See ${first.key}.` });
      let late: () => void = () => undefined;
      const wait = new Promise<void>((r) => (late = r));
      const [from, to] = way === "Back" ? [first, second] : [second, first];
      if (way === "Back") await openTask(page, to.id);
      await page.route(`**/tasks/${from.id}/parts/panels`, async (route) => {
        const answer = await route.fetch();
        await wait;
        await route.fulfill({ response: answer }).catch(() => undefined); // it may be aborted by then
      });
      if (way === "Back") {
        await page.locator("#task-desc").getByRole("link", { name: from.key }).click();
        await expect(page.locator("h1")).toHaveText("FirstTask");
        await page.goBack();
      } else {
        await openTask(page, from.id);
        await page.locator("#task-desc").getByRole("link", { name: to.key }).click();
      }
      await expect(page.locator("h1")).toHaveText(way === "Back" ? "SecondTask" : "FirstTask");
      await expect(page.locator("#task-links")).toHaveAttribute("hx-get", `/tasks/${to.id}/links`);
      late();
      await page.waitForTimeout(700);
      for (const card of ["links", "scenarios", "report"]) {
        await expect(page.locator(`#task-${card}`)).toHaveAttribute("hx-get", `/tasks/${to.id}/${card}`);
      }
    });
  }

  test("cards that come late do not get into the next row's detail column", async ({ page, request }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const first = await createTaskAPI(request, projectId, "FirstRow");
    const second = await createTaskAPI(request, projectId, "SecondRow");
    const go: Record<string, () => void> = {};
    for (const id of [first.id, second.id]) {
      const wait = new Promise<void>((r) => (go[id] = r));
      await page.route(`**/tasks/${id}/parts/schedule`, async (route) => {
        const answer = await route.fetch();
        await wait;
        await route.fulfill({ response: answer });
      });
    }
    await page.goto("/all");
    const peek = async (id: string) => {
      const asked = page.waitForRequest(`**/tasks/${id}/parts/schedule`);
      await page.locator(`tr[data-peek*="${id}"]`).getByText("todo", { exact: true }).click();
      await asked;
    };
    await peek(first.id);
    await peek(second.id);
    go[first.id]!();
    await page.waitForTimeout(500);
    await expect(page.locator("#gtd-schedule")).toHaveText("loading schedule…");
    go[second.id]!();
    await expect(page.locator("#gtd-schedule")).toHaveAttribute("hx-get", `/tasks/${second.id}/gtd/summary`);
  });

  // The first load on a slow connection: its answer was read before the change.
  // The same for a card of a group, one that loads alone and the open tab.
  for (const { part, own, card, text, change } of [
    { part: "parts/panels", own: "links", card: "#task-links", text: "Link 1", change: "add_link" },
    { part: "questions", own: "questions", card: "#task-questions", text: "Blue or green?", change: "ask_owner" },
    { part: "tab/comments", own: "tab/comments", card: "#comment-list", text: "an early note", change: "comment_task" },
  ]) {
    test(`a change while ${part} loads for the first time shows without a reload`, async ({ page, request }) => {
      const { id, key } = await createTaskAPI(request, projectId, "EarlyPush");
      let free: () => void = () => undefined;
      let read: () => void = () => undefined;
      const old = new Promise<void>((r) => (read = r));
      await page.route(
        `**/tasks/${id}/${part}`,
        async (route) => {
          const response = await route.fetch(); // read before the change
          read();
          await new Promise<void>((r) => (free = r));
          return route.fulfill({ response });
        },
        { times: 1 },
      );
      const asked: string[] = [];
      page.on("request", (r) => {
        const { pathname } = new URL(r.url());
        if (pathname.startsWith(`/tasks/${id}/`)) asked.push(pathname.slice(`/tasks/${id}/`.length));
      });
      const live = page.waitForResponse("**/events/stream?*");
      await page.goto(`/tasks/${id}`);
      await live;
      await old;
      if (change === "ask_owner") await askQuestionAPI(request, key, text);
      else if (change === "comment_task") await callToolAPI(request, change, { task_key: key, body: text });
      else await callToolAPI(request, change, { task_key: key, url: "https://example.com/1", title: text });
      await page.waitForTimeout(1500); // the push is there within 700 ms
      free();
      await expect(page.locator(card)).toContainText(text);
      await page.waitForTimeout(1000);
      // Asked for once more, not in a loop.
      expect(asked.filter((p) => p === own).length, asked.join(" ")).toBe(part === own ? 2 : 1);
      // A card of that group that the change is not about is not read again.
      expect(asked.filter((p) => p === "pages"), asked.join(" ")).toEqual([]);
    });
  }

  test("a delivery push before its group has answered is not lost", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "EarlyPush");
    let late: () => void = () => undefined;
    const wait = new Promise<void>((r) => (late = r));
    await page.route(`**/tasks/${id}/parts/details`, async (route) => {
      const answer = await route.fetch();
      await wait;
      await route.fulfill({ response: answer });
    });
    await openTask(page, id);
    const own = page.waitForResponse(`**/tasks/${id}/delivery`);
    await page.evaluate((task) => document.body.dispatchEvent(new CustomEvent(`task-panel-delivery-${task}`)), id);
    await own;
    await expect(page.locator("#task-delivery[data-part-empty]")).toHaveCount(0);
    await page.locator("#task-delivery").evaluate((el) => el.setAttribute("data-kept", ""));
    late();
    await expect(page.locator("#task-tags")).toHaveAttribute("hx-get", `/tasks/${id}/tags`);
    await expect(page.locator("#task-delivery")).toHaveAttribute("data-kept", "");
  });

  test("a card refreshed while its group loads is not put back to the older one", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "OlderGroup");
    let late: () => void = () => undefined;
    const wait = new Promise<void>((r) => (late = r));
    await page.route(`**/tasks/${id}/parts/details`, async (route) => {
      const answer = await route.fetch();
      await wait;
      await route.fulfill({ response: answer });
    });
    await openTask(page, id);
    await callToolAPI(request, "comment_task", { task_key: key, body: "wakes nothing in the head" });
    await page.evaluate((task) => document.body.dispatchEvent(new CustomEvent(`task-changed-${task}`)), id);
    // The refreshed head draws the delivery line in place.
    await expect(page.locator("#task-delivery")).toHaveAttribute("hx-get", `/tasks/${id}/delivery`);
    await page.locator("#task-delivery").evaluate((el) => el.setAttribute("data-kept", ""));
    late();
    await expect(page.locator("#task-tags")).toHaveAttribute("hx-get", `/tasks/${id}/tags`);
    await expect(page.locator("#task-delivery")).toHaveAttribute("data-kept", "");
  });

  test("a title typed after an empty one was refused is saved on leaving the field", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "OldTitle");
    await openTask(page, id);
    await page.locator("#task-title").click();
    const field = page.locator('#task-title input[name="title"]');
    await field.fill("");
    await field.press("Enter"); // the browser refuses it, no request is sent
    await field.pressSequentially("NewTitle");
    await page.locator('textarea[name="body"]').click();
    await expect(page.locator("h1")).toHaveText("NewTitle");
    await page.reload();
    await expect(page.locator("h1")).toHaveText("NewTitle");
  });

  test("Escape in the title editor saves nothing, also when typing goes on", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "KeptTitle");
    await openTask(page, id);
    await page.locator("#task-title").click();
    const field = page.locator('#task-title input[name="title"]');
    // A slow answer leaves the editor on the page for a moment after Escape.
    await page.route("**/inline/title", async (route) => {
      await new Promise((done) => setTimeout(done, 1000));
      await route.continue();
    });
    const saves: string[] = [];
    page.on("request", (r) => {
      if (r.method() === "PUT") saves.push(r.url());
    });
    await field.press("Escape");
    await field.pressSequentially(" more");
    await page.locator('textarea[name="body"]').click();
    await expect(page.locator("h1")).toHaveText("KeptTitle");
    expect(saves).toEqual([]);
  });

  test("the Attachments header: only + FILE picks a file, the help opens", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "FileTask");
    for (const width of [390, 1280]) {
      await page.setViewportSize({ width, height: 900 });
      await openTask(page, id);
      let picked = false;
      page.on("filechooser", () => (picked = true));
      await page.locator("#att-h").click();
      await page.locator("#task-attachments .t-h button").first().click();
      await expect(page.locator("#help-attachments")).toBeVisible();
      expect(picked, `file picker opened at ${width}`).toBe(false);
    }
  });

  test("a link that an agent adds or removes shows without a reload", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "AgentLinkTask");
    await openTask(page, id);
    const url = "https://example.com/standup";
    const link = page.locator("#task-links").getByRole("link", { name: "Standup" });
    await callToolAPI(request, "add_link", { task_key: key, kind: "doc", title: "Standup", url });
    await expect(link).toBeVisible();
    await callToolAPI(request, "remove_link", { task_key: key, url });
    await expect(link).toHaveCount(0);
  });

  test("a link removed while the panel still loads does not stay on the page", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "SlowLinkTask");
    await openTask(page, id);
    // A slow connection: the answer is read at once and comes 2 s later.
    let asked = 0;
    await page.route(`**/tasks/${id}/links`, async (route) => {
      asked++;
      const response = await route.fetch();
      await new Promise((done) => setTimeout(done, 2000));
      await route.fulfill({ response });
    });
    const url = "https://example.com/standup";
    await callToolAPI(request, "add_link", { task_key: key, kind: "doc", title: "Standup", url });
    await expect.poll(() => asked).toBe(1);
    await callToolAPI(request, "remove_link", { task_key: key, url });
    const link = page.locator("#task-links").getByRole("link", { name: "Standup" });
    await expect(link).toBeVisible(); // the first answer, read before the removal
    await expect(link).toHaveCount(0);
    expect(asked, "one more request, not a loop").toBe(2);
  });

  test("slow cards that hear the same push do not wake each other", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "SlowCardsTask");
    await openTask(page, id);
    // Every live card of the page answers late, each after its own time.
    const asked = new Map<string, number>();
    await page.route(`**/tasks/${id}/**`, async (route) => {
      const path = new URL(route.request().url()).pathname;
      asked.set(path, (asked.get(path) ?? 0) + 1);
      const response = await route.fetch();
      await new Promise((done) => setTimeout(done, 900 + 200 * (asked.size % 4)));
      await route.fulfill({ response });
    });
    const total = () => [...asked.values()].reduce((sum, n) => sum + n, 0);
    await callToolAPI(request, "update_task", { task_key: key, priority: "high" });
    await expect.poll(total).toBeGreaterThan(1);
    await callToolAPI(request, "update_task", { task_key: key, priority: "low" });
    await page.waitForTimeout(6000); // both rounds are over, however slow
    const settled = total();
    await page.waitForTimeout(5000);
    expect(total(), JSON.stringify([...asked])).toBe(settled);
    // One push, one push during it, one repeat for that.
    expect(Math.max(...asked.values()), JSON.stringify([...asked])).toBeLessThanOrEqual(3);
  });

  test("the help of the Scenarios panel opens", async ({ page, request }) => {
    const { id, key } = await createTaskAPI(request, projectId, "ScenarioTask");
    await callToolAPI(request, "update_task", { task_key: key, scenarios: [{ text: "@test\nScenario: it works\n  Then it works" }] });
    await openTask(page, id);
    await expect(page.locator("#help-scenarios")).toHaveCount(1);
    await page.locator("#task-scenarios .t-sp-meter button").click();
    await expect(page.locator("#help-scenarios")).toBeVisible();
  });

  test("the tag field shows the keyboard focus", async ({ page, request }) => {
    const { id } = await createTaskAPI(request, projectId, "FocusTask");
    await openTask(page, id);
    await page.locator("#task-tag-input").focus();
    await expect(page.locator("#task-tag-input")).toHaveCSS("outline-style", "solid");
  });

  test("orange and cyan text is readable in the light theme and unchanged in the dark one", async ({ page, request }) => {
    const other = await createTaskAPI(request, projectId, "OtherTask");
    const { id, key } = await createTaskAPI(request, projectId, "ColourTask", {
      description: `See ${other.key} and run \`make test\`.\n\n\`\`\`bash\necho $HOME | sort --unique\n\`\`\``,
    });
    await callToolAPI(request, "update_task", { task_key: key, flagged: true });
    await callToolAPI(request, "comment_task", { task_key: key, body: "A note with `code`." });
    await callToolAPI(request, "report_progress", { task_key: key, summary: "Half way", commits: [{ sha: "abcdef1234567", title: "feat: pay" }] });
    await openTask(page, id);
    const orange = "rgb(240, 138, 36)";
    const cyan = "rgb(79, 209, 224)";
    const texts: [string, string][] = [
      ["#task-desc a", orange],
      ["#task-desc p code", orange],
      ["#task-desc .chroma code", orange],
      ['#gtd-panel span:text-is("⚑ flagged")', orange],
      ['#comment-list a:text-is("see report")', orange],
      ["#comment-list code", orange],
      ["#task-report .t-sha b", orange],
      ["#comment-list span.font-bold", cyan],
      [".t-ev-src:has-text('◆')", cyan],
    ];
    for (const [selector, dark] of texts) {
      expect((await contrast(page, selector, "light")).ratio, `${selector} in light`).toBeGreaterThanOrEqual(4.5);
      expect((await contrast(page, selector, "dark")).color, `${selector} in dark`).toBe(dark);
    }
  });
});

test.describe("Small texts", () => {
  test("small texts are readable in both themes", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Small"));
    const { id, key } = await createTaskAPI(request, projectId, "SmallTextTask", {
      description: "```go\n// a comment\nx := 1 + 2\n```\n\n```diff\n-old\n+new\n```",
    });
    await callToolAPI(request, "update_task", { task_key: key, status: "in_progress", due_at: "2020-01-01", scenarios: [{ text: "@ui\nScenario: it works\n  Then it works" }] });
    await callToolAPI(request, "add_link", { task_key: key, kind: "doc", title: "Notes", url: "https://example.com/notes" });
    const readable = async (selector: string) => {
      await expect(page.locator(selector).first(), selector).toBeVisible();
      for (const theme of ["light", "dark"] as const) {
        // Polled: a colour may still be on its way from the other theme.
        const ratio = async () => (await contrast(page, selector, theme)).ratio;
        await expect.poll(ratio, { message: `${selector} in ${theme}`, timeout: 2000 }).toBeGreaterThanOrEqual(4.5);
      }
    };

    await callToolAPI(request, "report_progress", { task_key: key, summary: "Half way", done: ["The first half"], risks: ["The second half"] });

    await openTask(page, id);
    // The marks of a report are ::before: read their colour from the element that has it.
    for (const mark of [".t-blk-done li", ".t-blk-risk li"]) {
      await page.locator(`#task-report ${mark}`).first().evaluate((li) => {
        const copy = li.appendChild(document.createElement("i"));
        copy.className = "mark-copy";
        copy.textContent = "x";
        new MutationObserver(paint).observe(document.documentElement, { attributes: true });
        function paint() {
          copy.style.color = getComputedStyle(li, "::before").color;
        }
        paint();
      });
      await readable(`#task-report ${mark} .mark-copy`);
    }
    for (const token of [".c1", ".o", ".gd"]) await readable(`#task-desc .chroma ${token}`);
    await page.locator("#task-links .t-link-del").first().hover();
    await readable("#task-links .t-link-del");
    await page.locator('[hx-get$="/tab/history"]').first().click();
    await readable('td:text-is("→")');

    await page.goto(`/t/${key}/scenarios`);
    await page.evaluate(() => document.querySelectorAll("details").forEach((d) => (d.open = true)));
    await readable(".t-sp-ln");
    await page.locator(".t-sp-hov").first().locator("..").hover(); // the row under the pointer has its own colour
    await page.locator(".t-sp-hov .t-link-del").first().hover();
    await readable(".t-sp-hov .t-link-del");

    await page.goto("/overdue");
    await readable('.t-nav a[aria-current="page"] .t-k');
    await readable('.t-nav a[aria-current="page"] .t-n.t-s-red');
    await deleteProjectAPI(request, projectId);
  });
});

// A row that goes away gives its place to the next one, so the second click of a
// double click lands on the button of a row nobody meant to touch.
test.describe("A double click on a remove button removes one row", () => {
  let projectId = "";
  let id = "";
  let key = "";

  test.beforeEach(async ({ page, request }) => {
    projectId = await createProjectAPI(request, uniqueName("Dbl"));
    ({ id, key } = await createTaskAPI(request, projectId, "The task"));
    // The time of the page stands still until the test moves it: how long a slow
    // machine needs between two clicks does not count.
    await page.addInitScript(() => {
      let now = 10_000;
      performance.now = () => now;
      (window as any).passTime = (ms: number) => void (now += ms);
    });
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  const passTime = (page: Page, ms: number) => page.evaluate((ms) => (window as any).passTime(ms), ms);

  // place is the middle of the first button.
  async function place(buttons: Locator): Promise<[number, number]> {
    await buttons.first().scrollIntoViewIfNeeded();
    const box = (await buttons.first().boundingBox())!;
    return [box.x + box.width / 2, box.y + box.height / 2];
  }

  // twice clicks the first of the three buttons and then, when its row is gone,
  // the same place again, where the next button is by now.
  async function twice(page: Page, buttons: Locator): Promise<void> {
    await expect(buttons).toHaveCount(3);
    const [x, y] = await place(buttons);
    await page.mouse.click(x, y);
    await expect(buttons).toHaveCount(2);
    // The list closes up a moment after the row is gone.
    const next = () => buttons.first().evaluate((b, [x, y]) => b.contains(document.elementFromPoint(x, y)), [x, y]);
    await expect.poll(next, "the next button is under the pointer").toBe(true);
    let sent = 0;
    page.on("request", (r) => void (r.method() !== "GET" && sent++));
    await passTime(page, 300);
    await page.mouse.click(x, y);
    await page.waitForTimeout(300);
    expect(sent, "requests of the second click").toBe(0);
    await expect(buttons).toHaveCount(2);
    // A click that is not part of a double click works.
    await passTime(page, 700);
    await page.mouse.click(x, y);
    await expect(buttons).toHaveCount(1);
  }

  async function threeInInbox(page: Page, request: APIRequestContext): Promise<Locator> {
    const left = await (await request.get("/api/v1/inbox")).json();
    for (const it of left.data ?? []) await request.delete(`/api/v1/inbox/${it.id}`);
    for (const content of ["first", "second", "third"]) {
      expect((await request.post("/api/v1/inbox", { data: { content } })).ok()).toBeTruthy();
    }
    await page.goto("/inbox");
    const buttons = page.getByRole("button", { name: "Discard inbox item" });
    await expect(buttons).toHaveCount(3);
    return buttons;
  }

  test("inbox items", async ({ page, request }) => {
    await twice(page, await threeInInbox(page, request));
  });

  test("rows at different places, and the keyboard, are not held back", async ({ page, request }) => {
    const buttons = await threeInInbox(page, request);
    const last = (await buttons.last().boundingBox())!;
    await page.mouse.click(...(await place(buttons)));
    await expect(buttons).toHaveCount(2);
    // The third row is where the last one was, less the row that went.
    const now = (await buttons.last().boundingBox())!;
    expect(now.y).toBeLessThan(last.y);
    await buttons.last().click();
    await expect(buttons).toHaveCount(1);
    await buttons.first().press("Enter");
    await expect(buttons).toHaveCount(0);
  });

  test("a second tap a little beside the first one does nothing", async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const buttons = await threeInInbox(page, request);
    const [x, y] = await place(buttons);
    await page.mouse.click(x - 24, y);
    await expect(buttons).toHaveCount(2);
    await page.mouse.click(x + 24, y);
    await page.waitForTimeout(300);
    await expect(buttons).toHaveCount(2);
  });

  test("a delete that failed can be tried again at once", async ({ page, request }) => {
    const buttons = await threeInInbox(page, request);
    const [x, y] = await place(buttons);
    // The message would move the button away from the pointer.
    await page.addStyleTag({ content: ".t-form-error { display: none !important; }" });
    await page.route("/inbox/*", (route) => route.fulfill({ status: 500, body: "" }), { times: 1 });
    const failed = page.waitForResponse((r) => r.request().method() === "DELETE" && r.status() === 500);
    await page.mouse.click(x, y);
    await failed;
    await page.waitForTimeout(200);
    await page.mouse.click(x, y);
    await expect(buttons).toHaveCount(2);
  });

  test("accepted answers", async ({ page, request }) => {
    for (const text of ["Which one?", "How many?", "What next?"]) await askQuestionAPI(request, key, text);
    await openTask(page, id);
    await twice(page, page.getByRole("button", { name: /^Accept the recommendation for / }));
  });

  test("done checkboxes of a task list", async ({ page, request }) => {
    for (const title of ["one", "two"]) await createTaskAPI(request, projectId, title);
    await page.goto("/next");
    await twice(page, page.getByRole("button", { name: /^Complete / }));
  });

  for (const [status, name] of [
    ["review", "Back to work"],
    ["someday", "Do it"],
  ] as const) {
    test(`the weekly review, ${status}`, async ({ page, request }) => {
      for (const title of ["one", "two"]) await createTaskAPI(request, projectId, title);
      for (const n of [1, 2, 3]) {
        const task_key = key.replace(/\d+$/, String(n));
        if (status === "review") await callToolAPI(request, "update_task", { task_key, status: "in_progress" });
        await callToolAPI(request, "update_task", { task_key, status });
      }
      // No scrolling: at the end of a long page a row that goes moves everything.
      await page.setViewportSize({ width: 1280, height: 4000 });
      await page.goto("/review");
      // Only the rows of this project: the page may hold others.
      await twice(page, page.getByRole("button", { name: `${name} ${key.replace(/\d+$/, "")}` }));
    });
  }

  test("tags", async ({ page, request }) => {
    for (const value of ["aa", "bb", "cc"]) await callToolAPI(request, "set_tag", { task_key: key, key: "topic", value });
    await openTask(page, id);
    await twice(page, page.getByRole("button", { name: /^Remove tag / }));
  });

  test("dependencies", async ({ page, request }) => {
    const others = [];
    for (const title of ["one", "two", "six"]) others.push((await createTaskAPI(request, projectId, title)).key);
    await callToolAPI(request, "update_task", { task_key: key, depends_on: others });
    await openTask(page, id);
    await page.locator("#gtd-toggle").click();
    await twice(page, page.getByRole("button", { name: /^Remove dependency / }));
  });

  test("reminders", async ({ page, request }) => {
    for (let i = 0; i < 3; i++) {
      const made = await request.post(`/tasks/${id}/gtd/reminders`, { form: { cron: "0 9 * * 1", channel: "email", target: "" } });
      expect(made.ok(), await made.text()).toBeTruthy();
    }
    await openTask(page, id);
    await page.locator("#gtd-toggle").click();
    await twice(page, page.getByRole("button", { name: "Delete reminder" }));
  });

  test("scheduled messages", async ({ page, request }) => {
    const sessionId = "5b0c8a52-0000-4000-8000-000000000001";
    await sendHookAPI(request, { session_id: sessionId, hook_event_name: "SessionStart", cwd: "/work/acme" });
    // An agent may schedule only to a session that works in the task's project.
    const rule = await request.post(`/projects/${projectId}/agent-routes`, { form: { kind: "cwd_prefix", pattern: "/work/acme" } });
    expect(rule.ok(), await rule.text()).toBeTruthy();
    for (let i = 0; i < 3; i++) {
      const at = new Date(Date.now() + 86_400_000).toISOString();
      await callToolAPI(request, "schedule_session_message", { task_key: key, session_id: sessionId, at, text: "run the import" });
    }
    await openTask(page, id);
    await twice(page, page.getByRole("button", { name: /^Cancel the message to / }));
  });
});

// The pressed button goes away with its row, or is off while the request runs:
// either way the browser drops the focus to the page.
test.describe("The keyboard keeps its place in the Comments tab", () => {
  let projectId = "";
  let id = "";
  let key = "";
  const del = (page: Page, text: string) =>
    page.locator("#comment-list .py-2", { hasText: text }).getByRole("button", { name: "Delete comment" });

  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Kbd"));
    ({ id, key } = await createTaskAPI(request, projectId, "Keyboard"));
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("deleting goes on to the next comment, then to the one before, then to the field", async ({ page, request }) => {
    for (const body of ["note one", "note two", "note three"]) await callToolAPI(request, "comment_task", { task_key: key, body });
    await openTask(page, id);
    page.on("dialog", (dialog) => dialog.accept());
    const rows = page.locator("#comment-list .py-2");
    const texts = await rows.allInnerTexts();
    const nth = (i: number) => /note \w+/.exec(texts[i])![0];
    await del(page, nth(1)).focus();
    await page.keyboard.press("Enter");
    await expect(rows).toHaveCount(2);
    await expect(del(page, nth(2))).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(rows).toHaveCount(1);
    await expect(del(page, nth(0))).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(rows).toHaveCount(0);
    await expect(page.locator(`#comment-${id}`)).toBeFocused();
  });

  test("a push neither takes the focus nor loses it", async ({ page, request }) => {
    await callToolAPI(request, "comment_task", { task_key: key, body: "note one" });
    await openTask(page, id);
    await del(page, "note one").focus();
    await callToolAPI(request, "comment_task", { task_key: key, body: "note two" });
    await expect(page.locator("#comment-list")).toContainText("note two");
    await expect(del(page, "note one")).toBeFocused();
  });

  test("a delete with the mouse does not move the focus to another button", async ({ page, request }) => {
    for (const body of ["note one", "note two"]) await callToolAPI(request, "comment_task", { task_key: key, body });
    await openTask(page, id);
    page.on("dialog", (dialog) => dialog.accept());
    await del(page, "note one").click();
    await expect(page.locator("#comment-list .py-2")).toHaveCount(1);
    await page.waitForTimeout(300);
    await expect(page.locator("body")).toBeFocused();
  });

  test("a mouse press on a button that Tab had reached does not move the focus either", async ({ page, request }) => {
    for (const body of ["note one", "note two"]) await callToolAPI(request, "comment_task", { task_key: key, body });
    await openTask(page, id);
    page.on("dialog", (dialog) => dialog.accept());
    await del(page, "note one").focus();
    await del(page, "note one").click();
    await expect(page.locator("#comment-list .py-2")).toHaveCount(1);
    await page.waitForTimeout(300);
    await expect(page.locator("body")).toBeFocused();
  });

  for (const late of ["request", "answer"]) {
    test(`a push while the ${late} of a delete is on its way keeps the place`, async ({ page, request }) => {
      for (const body of ["note one", "note two", "note three"]) await callToolAPI(request, "comment_task", { task_key: key, body });
      await openTask(page, id);
      page.on("dialog", (dialog) => dialog.accept());
      await page.route("**/comments/*", async (route) => {
        if (route.request().method() !== "DELETE") return route.continue();
        const answer = late === "answer" ? await route.fetch() : null;
        await new Promise((done) => setTimeout(done, 2500));
        await (answer ? route.fulfill({ response: answer }) : route.continue());
      });
      const rows = page.locator("#comment-list .py-2");
      const next = /note \w+/.exec((await rows.allInnerTexts())[1])![0];
      const gone = /note \w+/.exec((await rows.allInnerTexts())[0])![0];
      await del(page, gone).focus();
      await page.keyboard.press("Enter");
      await callToolAPI(request, "comment_task", { task_key: key, body: "a later one" });
      await expect(rows.filter({ hasText: "a later one" })).toHaveCount(1);
      await expect(rows.filter({ hasText: gone })).toHaveCount(0);
      await page.waitForTimeout(2600);
      await expect(del(page, next)).toBeFocused();
    });
  }

  for (const name of ["Command", "Comment"]) {
    test(`an answer that comes after ${name} was sent shows, and the button keeps the focus`, async ({ page, request }) => {
      await openTask(page, id);
      const form = page.locator(`form[hx-post="/tasks/${id}/comments"]`);
      // No session runs here, so the answer to a Command that was sent is made up.
      if (name === "Command") {
        await page.route(`**/tasks/${id}/comments`, (route) => route.fulfill({ contentType: "text/html", body: '<div id="comment-list"></div>' }));
      }
      await form.locator("textarea").fill("run the import");
      const send = form.getByRole("button", { name, exact: true });
      await send.focus();
      await page.keyboard.press("Enter");
      await expect(form.locator("textarea")).toHaveValue("");
      await callToolAPI(request, "comment_task", { task_key: key, body: "the import ran" });
      await expect(page.locator("#comment-list")).toContainText("the import ran");
      await expect(send).toBeFocused();
      // Text that is being written still holds the refresh.
      await form.locator("textarea").fill("and now");
      await send.focus();
      await callToolAPI(request, "comment_task", { task_key: key, body: "one more" });
      await page.waitForTimeout(2500);
      await expect(form.locator("textarea")).toHaveValue("and now");
    });
  }

  test("a refused Command keeps the text and the focus on the button", async ({ page }) => {
    await openTask(page, id);
    const form = page.locator(`form[hx-post="/tasks/${id}/comments"]`);
    await form.locator("textarea").fill("run the import");
    const command = form.getByRole("button", { name: "Command", exact: true });
    await command.focus();
    await page.keyboard.press("Enter");
    await expect(form.locator(".t-form-error")).toBeVisible();
    await expect(form.locator("textarea")).toHaveValue("run the import");
    await expect(command).toBeFocused();
    // Kept as a note instead: the form empties and the focus stays on its button.
    await page.keyboard.press("Tab");
    await page.keyboard.press("Enter");
    await expect(page.locator("#comment-list")).toContainText("run the import");
    await expect(form.locator("textarea")).toHaveValue("");
    await expect(form.getByRole("button", { name: "Comment", exact: true })).toBeFocused();
  });

  test("any other form that is refused gives its button the focus back", async ({ page }) => {
    await openTask(page, id);
    await page.locator("#task-tab-nav").getByRole("button", { name: "Room" }).click();
    const form = page.locator("#room-form");
    await page.route(`**${await form.getAttribute("hx-post")}`, (route) => route.fulfill({ status: 422, headers: { "X-Error": "refused" }, body: "" }));
    await form.getByRole("textbox").fill("who runs the import?");
    const send = form.getByRole("button", { name: "Send to members" });
    await send.focus();
    await page.keyboard.press("Enter");
    await expect(form.locator(".t-form-error")).toContainText("refused");
    await expect(send).toBeFocused();
  });
});
