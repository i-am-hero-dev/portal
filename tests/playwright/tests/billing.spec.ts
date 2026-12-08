import { test, expect } from "@playwright/test";

test.describe("Billing (authenticated)", () => {
  test("billing page loads", async ({ page }) => {
    await page.goto("/billing");
    await expect(page).not.toHaveURL(/\/login/);
    // Should render subscription/billing content.
    await expect(page.locator("body")).toContainText(
      /billing|subscription|plan|free/i
    );
  });

  test("billing page returns 200", async ({ request }) => {
    const resp = await request.get("/billing");
    expect(resp.ok()).toBeTruthy();
  });
});
