import { test, expect } from "@playwright/test";

test.describe("Authentication Pages", () => {
  test("login page renders with OAuth buttons", async ({ page }) => {
    await page.goto("/login");
    await expect(page).toHaveTitle(/Sign In/i);
    await expect(page.locator("body")).toContainText("Sign in with GitHub");
  });

  test("login page shows error on denied", async ({ page }) => {
    await page.goto("/login?error=denied");
    // The denied error shows "We need access to verify your identity."
    await expect(page.locator("body")).toContainText("verify your identity");
  });

  test("login page shows error on failed", async ({ page }) => {
    await page.goto("/login?error=failed");
    await expect(page.locator("body")).toContainText(/try again|went wrong|error/i);
  });

  test("magic link sent page renders", async ({ page }) => {
    await page.goto("/magic-link-sent");
    await expect(page.locator("body")).toContainText(/check.*email|magic.*link|sent/i);
  });

  test("unauthenticated access to /projects returns 401", async ({
    request,
  }) => {
    const resp = await request.get("/projects");
    expect(resp.status()).toBe(401);
  });

  test("unauthenticated access to /billing returns 401", async ({
    request,
  }) => {
    const resp = await request.get("/billing");
    expect(resp.status()).toBe(401);
  });

  test("unauthenticated access to /profile returns 401 or redirects", async ({
    request,
  }) => {
    const resp = await request.get("/profile", { maxRedirects: 0 });
    // Profile may redirect to login (302) or return 401.
    expect([302, 401]).toContain(resp.status());
  });
});

test.describe("Auth API", () => {
  test("OAuth start with unknown provider returns 400", async ({
    request,
  }) => {
    const resp = await request.get("/auth/unknown", {
      maxRedirects: 0,
    });
    expect(resp.status()).toBe(400);
  });

  test("magic link with empty email returns 400", async ({ request }) => {
    const resp = await request.post("/auth/magic-link", {
      form: { email: "" },
    });
    expect(resp.status()).toBe(400);
  });

  test("magic link verify without token redirects to login", async ({
    page,
  }) => {
    await page.goto("/auth/magic-link/verify");
    await expect(page).toHaveURL(/\/login\?error=failed/);
  });

  test("logout redirects to login", async ({ page }) => {
    // POST to logout should redirect to login page.
    const resp = await page.request.post("http://localhost:3000/auth/logout");
    // May redirect or return login page.
    expect([200, 302, 303]).toContain(resp.status());
  });
});
