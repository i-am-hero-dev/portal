import { test, expect } from "@playwright/test";

test.describe("Profile (authenticated)", () => {
  test("profile page loads", async ({ page }) => {
    await page.goto("/profile");
    await expect(page).not.toHaveURL(/\/login/);
    // Should show profile content — email or display name.
    await expect(page.locator("body")).toContainText(
      /profile|e2e-test@iamhero\.dev/i
    );
  });

  test("profile page contains user email", async ({ page }) => {
    await page.goto("/profile");
    await expect(page.locator("body")).toContainText("e2e-test@iamhero.dev");
  });

  test("update profile display name", async ({ request }) => {
    const resp = await request.put("/auth/profile", {
      headers: { "Content-Type": "application/json" },
      data: { displayName: "E2E Tester" },
    });
    expect(resp.ok()).toBeTruthy();
    const body = await resp.json();
    expect(body.data.displayName).toBe("E2E Tester");
  });
});
