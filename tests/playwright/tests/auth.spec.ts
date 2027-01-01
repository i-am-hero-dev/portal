// covers: internal/auth/views/login* internal/auth/views/magic* internal/devicelogin/views internal/hookpair/views internal/oauth
import { test, expect } from "@playwright/test";

test.describe("Authentication Pages", () => {
  test("login page renders with a way to sign in", async ({ page }) => {
    await page.goto("/login");
    await expect(page).toHaveTitle(/Sign In/i);
    await expect(page.getByText("No sign-in methods are configured.")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Sign in from another device" })).toBeVisible();
  });

  for (const name of ["GitHub", "Google", "Apple"]) {
    test(`login page has a button for ${name} that starts its sign-in`, async ({ page, request }) => {
      const provider = name.toLowerCase();
      const start = await request.get(`/auth/${provider}`, { maxRedirects: 0 });
      const link = page.getByRole("link", { name: `Continue with ${name}` });
      await page.goto("/login");
      if (start.status() === 400) await expect(link).toHaveCount(0); // no button that leads nowhere
      test.skip(start.status() === 400, `This hub has no ${name} sign-in configured`);
      expect([302, 303, 307]).toContain(start.status());
      await expect(link).toHaveAttribute("href", `/auth/${provider}`);
    });
  }

  test("login page shows error on denied", async ({ page }) => {
    await page.goto("/login?error=denied");
    // The denied error shows "We need access to verify your identity."
    await expect(page.locator("body")).toContainText("verify your identity");
  });

  test("login page shows error on failed", async ({ page }) => {
    await page.goto("/login?error=failed");
    await expect(page.locator("body")).toContainText(/try again|went wrong|error/i);
  });

  test("an address that cannot get a mail comes back to the form with the reason", async ({ page }) => {
    await page.goto("/login");
    const email = page.getByLabel("email");
    test.skip((await email.count()) === 0, "This hub sends no sign-in mail");
    await email.fill("alice@example"); // the browser's own check lets it through
    await page.getByRole("button", { name: "Send link" }).click();
    await expect(page).toHaveURL(/\/login\?error=email/);
    await expect(page.getByRole("alert")).toHaveText("We cannot send a link to that address. Check the spelling and type it again.");
    await expect(email).toBeFocused();
  });

  test("the sign-in page of a demo visitor offers nothing the demo refuses", async ({ page }) => {
    const started = await page.request.post("/demo");
    test.skip(!started.ok(), "This hub has no demo");
    await page.goto("/login");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Sign in from another device" })).toHaveCount(0);
  });

  test("a denied sign-in from another device leaves only the ways on", async ({ page, playwright, baseURL }) => {
    await page.goto("/login");
    await page.getByRole("button", { name: "Sign in from another device" }).click();
    const code = await page.getByTestId("user-code").innerText();
    await expect(page.getByRole("button", { name: "Cancel" })).toBeVisible();

    const owner = await playwright.request.newContext({ baseURL });
    await owner.post("/auth/dev-login", { data: { email: "e2e-device@example.com" } });
    const found = await owner.post("/approve/code", { form: { code }, headers: { "Sec-Fetch-Site": "same-origin" } });
    const l = new URL(found.url()).searchParams.get("l")!;
    await owner.post("/approve", { form: { l, decision: "deny" }, headers: { "Sec-Fetch-Site": "same-origin" } });
    await owner.dispose();

    await expect(page.getByRole("alert")).toContainText("denied");
    await expect(page.getByRole("button", { name: "Start again" })).toBeFocused();
    await expect(page.getByRole("button", { name: "Cancel" })).toHaveCount(0);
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
    const resp = await page.request.post("/auth/logout");
    // May redirect or return login page.
    expect([200, 302, 303]).toContain(resp.status());
  });
});
