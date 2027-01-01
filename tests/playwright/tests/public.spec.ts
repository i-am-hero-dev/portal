// covers: internal/public/views internal/auth/views/login* internal/apps/assets/layouts static/js/theme.js internal/page/notfound* internal/apps/assets/css
import { test, expect } from "@playwright/test";

test.describe("Public Pages", () => {
  test("landing page returns content", async ({ request }) => {
    const resp = await request.get("/");
    // Landing page may return JSON 401 if behind auth, or HTML.
    const status = resp.status();
    expect([200, 401]).toContain(status);
  });

  test("login page has no console errors", async ({ page }) => {
    const errors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") {
        errors.push(msg.text());
      }
    });

    await page.goto("/login");
    await page.waitForLoadState("networkidle");

    expect(errors).toHaveLength(0);
  });

  test("login page loads CSS and renders styled content", async ({ page }) => {
    await page.goto("/login");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    // Without the stylesheet the panel has no frame.
    await expect(page.locator("section.t-panel")).toHaveCSS("border-top-width", "1px");
  });

  test("a dead shared link says what happened and fits a phone", async ({ page, baseURL }) => {
    const pages = new URL(baseURL!);
    pages.hostname = `pages.${pages.hostname}`;
    pages.pathname = "/p/ZZZZZZZZZZZZZZZZZZZZZZ";
    await page.setViewportSize({ width: 390, height: 844 });
    for (const colorScheme of ["dark", "light"] as const) {
      await page.emulateMedia({ colorScheme });
      const answer = await page.goto(pages.href);
      expect(answer!.status()).toBe(404);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("This page is not here");
      await expect(page.getByRole("link", { name: "iamhero.dev" })).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
      const worst = await page.evaluate(() => {
        const light = (color: string) => {
          const [r, g, b] = color.match(/[\d.]+/g)!.slice(0, 3).map((v) => {
            const c = Number(v) / 255;
            return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
          });
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        };
        const back = light(getComputedStyle(document.body).backgroundColor);
        return Math.min(...["h1", "p", "a"].map((s) => {
          const text = light(getComputedStyle(document.querySelector(s)!).color);
          return (Math.max(text, back) + 0.05) / (Math.min(text, back) + 0.05);
        }));
      });
      expect(worst, `contrast in the ${colorScheme} theme`).toBeGreaterThanOrEqual(4.5);
    }
  });

  test("the home page keeps the broad promise and one way to sign in", async ({ page }) => {
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/");
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("Ship your side projects");
      await expect(page.locator("main")).toContainText("AI-powered operating system for solo developers.");
      await expect(page.locator('main a[href="/login"]')).toHaveCount(1);
      await expect(page.getByRole("button", { name: "Try the demo" })).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });
});
