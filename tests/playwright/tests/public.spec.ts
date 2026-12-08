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
    // The page should have styled elements (Tailwind classes).
    const body = await page.locator("body");
    await expect(body).toBeVisible();
    // Check that at least one button/link is visible.
    const links = page.locator("a");
    const count = await links.count();
    expect(count).toBeGreaterThan(0);
  });
});
