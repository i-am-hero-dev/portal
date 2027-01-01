// covers: internal/page static/js/pages.js
import type { Page, Request } from "@playwright/test";
import { expect, test } from "./user";
import { cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, hasToolAPI, inTheme, publishPageAPI, uniqueName } from "./helpers";

const html = (n: number) => `<!doctype html><meta charset="utf-8"><title>Pick</title><h1>Content ${n}</h1><input data-field="why" aria-label="Why">
<script>
  document.querySelector("input").addEventListener("input", (e) => parent.postMessage({ type: "iamhero.answer", field: "why", value: e.target.value }, "*"));
  parent.postMessage({ type: "iamhero.ready", fields: ["why"] }, "*");
</script>`;

// typeAndCountSaves types into the open page and counts the saves it asks for.
async function typeAndCountSaves(page: Page): Promise<number> {
  let saves = 0;
  const count = (r: Request) => void (r.method() === "POST" && r.url().endsWith("/answers") && saves++);
  page.on("request", count);
  await page.frameLocator("iframe[data-page-frame]").getByLabel("Why").fill("green");
  await page.waitForTimeout(1000);
  page.off("request", count);
  return saves;
}

// The Pages panel lists the versions of a page an agent replaced.
test.describe("Versions of a page", () => {
  let projectId = "";
  let task = { id: "", key: "" };
  let pageId = "";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ request }) => {
    test.skip(!(await hasToolAPI(request, "page_upload_url")), "this hub has no pages (PAGES_BASE_URL)");
    projectId = await createProjectAPI(request, uniqueName("Versions"));
    task = await createTaskAPI(request, projectId, "Pick a frame");
    pageId = await publishPageAPI(request, task.key, html(1));
  });
  test.afterEach(async ({ request }) => {
    if (projectId) await deleteProjectAPI(request, projectId);
  });

  for (const width of [390, 1440]) {
    test(`open from a fold, the newest marked, at ${width}px`, async ({ page, request }) => {
      for (const n of [2, 3]) await publishPageAPI(request, task.key, html(n), pageId);
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/tasks/${task.id}`);
      const panel = page.locator("#task-pages");
      await expect(panel.locator(".t-page-row").getByText("v3", { exact: true })).toBeVisible();
      const fold = panel.locator("details.t-page-vers");
      await expect(fold.locator("li").first()).toBeHidden();
      await fold.locator("summary").click();
      await expect(fold.locator("li")).toHaveCount(3);
      await expect(fold.locator("li", { hasText: "NEWEST" })).toHaveCount(1);
      await expect(fold.locator("li").first()).toContainText(/v3.*NEWEST/s);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      for (const el of await fold.locator("summary, a").all()) expect((await el.boundingBox())!.height).toBeGreaterThanOrEqual(width < 768 ? 44 : 18);
      if (process.env.SHOTS) {
        for (const dark of [true, false]) {
          await inTheme(page, dark ? "dark" : "light", () => panel.screenshot({ path: `${process.env.SHOTS}/versions-${width}-${dark ? "dark" : "light"}.png` }));
        }
      }

      for (const n of [1, 2, 3]) {
        await page.goto(`/tasks/${task.id}`);
        await fold.locator("summary").click();
        await fold.locator("li", { hasText: `v${n}` }).getByRole("link").click();
        await expect(page.frameLocator("iframe[data-page-frame]").getByRole("heading")).toHaveText(`Content ${n}`);
        await expect(page.getByText(`Version ${n} of 3, read-only.`)).toBeVisible();
        expect(new URL(page.url()).search).toBe(`?v=${n}`);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        expect(await typeAndCountSaves(page)).toBe(0);
        await expect(page.locator("[data-page-status]")).toContainText("not saved: this view is read-only");
        if (process.env.SHOTS && n > 1) await page.screenshot({ path: `${process.env.SHOTS}/open-v${n}-${width}.png` });
      }
      // The link beside the note leads to the page itself, where answers are saved.
      await page.getByRole("link", { name: "Open to answer" }).click();
      await expect(page.frameLocator("iframe[data-page-frame]").getByRole("heading")).toHaveText("Content 3");
      await expect(page.getByText("read-only.")).toHaveCount(0);
      expect(await typeAndCountSaves(page)).toBe(1);
    });
  }

  test("a page never replaced has no mark and no fold; the fold follows a replace and stays open", async ({ page, request }) => {
    await page.goto(`/tasks/${task.id}`);
    const panel = page.locator("#task-pages");
    await expect(panel.locator(".t-page-row")).toBeVisible();
    await expect(panel.locator("details.t-page-vers")).toHaveCount(0);
    await expect(panel.getByText("v1", { exact: true })).toHaveCount(0);
    await page.waitForTimeout(1000); // the page's stream is open

    await publishPageAPI(request, task.key, html(2), pageId);
    const fold = panel.locator("details.t-page-vers");
    await expect(fold).toHaveCount(1, { timeout: 10_000 });
    await fold.locator("summary").click();
    await publishPageAPI(request, task.key, html(3), pageId);
    await expect(fold.locator("li")).toHaveCount(3, { timeout: 10_000 });
    await expect(fold.locator("li").first()).toBeVisible();
    await expect(fold.locator("summary")).toBeFocused();
  });
});
