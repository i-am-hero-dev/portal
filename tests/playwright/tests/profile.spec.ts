// covers: internal/auth/views/profile* internal/auth/views/vaults.go internal/vault
import { expect, test } from "./user";

test.describe("Profile (authenticated)", () => {
  test("profile page loads", async ({ page }) => {
    await page.goto("/profile");
    await expect(page).not.toHaveURL(/\/login/);
    // Should show profile content — email or display name.
    await expect(page.locator("body")).toContainText(
      /profile/i
    );
  });

  test("profile page contains user email", async ({ page, user }) => {
    await page.goto("/profile");
    await expect(page.locator("body")).toContainText(user.email);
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
