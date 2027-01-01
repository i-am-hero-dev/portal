// covers: internal/webhook internal/access/views internal/apitoken/views internal/runner/views/runners* internal/auth/views/profile* internal/auth/views/vaults.go
import type { APIRequestContext, Page } from "@playwright/test";
import { expect, test } from "./user";
import { cleanupTestProjects, createProjectAPI, deleteProjectAPI, expectPushKeepsCursor, pairMachineAPI, revokeMachineAPI, uniqueName, ownAddress } from "./helpers";

// The lists of the settings pages follow what changes while the page is open:
// nobody reloads in these tests.

const soon = { timeout: 2_500 }; // 2 s, and the last look

const machineName = (prefix: string) => uniqueName(prefix).toLowerCase().replace(/[^a-z0-9-]/g, "-");

// opened goes to the page and waits until its live connection is up. The hub
// refuses one over the limit of the account; the page then asks again after 15 s.
async function opened(page: Page, url: string): Promise<void> {
  const stream = page.waitForResponse((r) => r.url().includes("/events/stream") && r.ok());
  await page.goto(url);
  await stream;
}

async function createToken(page: Page, name: string): Promise<{ id: string; token: string }> {
  return page.evaluate(async (n) => {
    const r = await fetch("/api/tokens", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: n, scopes: ["tasks:read"] }) });
    const body = await r.json();
    return { id: body.data?.id, token: body.token };
  }, name);
}

test.describe("Settings lists follow changes", () => {
  test.beforeAll(async ({ request }) => cleanupTestProjects(request));

  test("runners: a machine that finishes pairing shows by itself", async ({ page, request }) => {
    const name = machineName("desk");
    const pair = async (r: APIRequestContext) => {
      const asked = await r.post("/api/runner/pair", { headers: ownAddress(), data: { name, host: name } });
      return (await asked.json()) as { code: string; secret: string };
    };
    const { code, secret } = await pair(request);
    let id = "";
    try {
      await opened(page, "/settings/runners");
      await page.locator("#runner-code").fill(code);
      await page.keyboard.press("Enter");
      await page.getByRole("button", { name: /^Approve/ }).click();
      await expect(page.locator("#pair-part")).toContainText(/approved/i);
      await expect(page.locator("#runners-list")).not.toContainText(name);
      const polled = await request.post("/api/runner/pair/poll", { data: { secret } });
      id = (await polled.json()).runnerID;
      expect(id).toBeTruthy();
      await expect(page.locator(`#runner-row-${id}`)).toContainText(name, soon);
      await expect(page.locator("#pair-part"), "the answer to the press stays").toContainText(/approved/i);
    } finally {
      if (id) await revokeMachineAPI(request, id).catch(() => undefined);
    }
  });

  test("runners: a refresh of the list leaves typed session rules alone", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Set"));
    const id = await pairMachineAPI(request, machineName("desk"), undefined, { version: "test" });
    try {
      // The page counts a quiet machine as offline by itself, at a time the answer names.
      await opened(page, "/settings/runners");
      await expect(page.locator(`#runner-row-${id}`)).toContainText("ONLINE");
      await expect(page.locator("#runners-list > [hx-trigger^='load delay:']")).toHaveAttribute("hx-trigger", /^load delay:([1-8]?\d|9[01])s$/);
      const rules = page.locator("#df-rules");
      await page.locator("#defaults-fold > summary").click();
      await rules.click();
      await page.keyboard.type("half a ");
      await page.route("**/settings/runners/panel", async (r) => {
        const answer = await r.fetch();
        await r.fulfill({ response: answer, body: (await answer.text()).replace(/ONLINE/g, "OFFLINE") });
      });
      const other = await pairMachineAPI(request, machineName("lap"), undefined, { version: "test" }); // a real push
      try {
        await expect(page.locator(`#runner-row-${id}`)).toContainText("OFFLINE", soon);
        await page.keyboard.type("sentence");
        await expect(rules).toBeFocused();
        await expect(rules).toHaveValue("half a sentence");
      } finally {
        await revokeMachineAPI(request, other).catch(() => undefined);
      }
    } finally {
      await revokeMachineAPI(request, id).catch(() => undefined);
      await deleteProjectAPI(request, projectId);
    }
  });

  test("access and tokens: a new token, its use and its end", async ({ page, context, playwright, baseURL }) => {
    const access = await context.newPage();
    await opened(access, "/settings/access");
    await opened(page, "/settings/tokens");
    await access.locator("#access-code-in").click();
    await access.keyboard.type("AB");
    const name = uniqueName("tok");
    const made = await createToken(page, name);
    expect(made.id).toBeTruthy();
    const row = page.locator(`#token-${made.id}`);
    await expect(row).toContainText(name, soon);
    await expect(access.locator(`#token-${made.id}`)).toContainText(name, soon);
    await expect(access.locator("#access-code-in")).toBeFocused();
    await expect(access.locator("#access-code-in")).toHaveValue("AB");

    const before = await row.innerText();
    const script = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] }, extraHTTPHeaders: { Authorization: `Bearer ${made.token}` } });
    expect((await script.get("/api/v1/tasks")).status(), "the token is accepted").not.toBe(401);
    await script.dispose();
    await expect.poll(() => row.innerText(), soon).not.toBe(before);

    await access.evaluate((id) => fetch(`/api/tokens/${id}`, { method: "DELETE" }), made.id);
    await expect(row).toHaveCount(0, soon);
    await expect(access.locator(`#token-${made.id}`)).toHaveCount(0, soon);
    await access.close();
  });

  test("access: a browser that signs in shows by itself", async ({ page, playwright, baseURL, user }) => {
    await opened(page, "/settings/access");
    const rows = page.getByTestId("session-row");
    const n = await rows.count();
    const other = await playwright.request.newContext({ baseURL, userAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", storageState: { cookies: [], origins: [] } });
    try {
      expect((await other.post("/auth/dev-login", { data: { email: user.email } })).ok()).toBeTruthy();
      await expect(rows).toHaveCount(n + 1, soon);
    } finally {
      await other.dispose();
    }
  });

  test("webhooks: a used inbox URL, with a half filled form below", async ({ page, context }) => {
    const other = await context.newPage();
    await opened(page, "/settings/webhooks");
    await page.locator("#wh-name").click();
    await page.keyboard.type("half");
    await other.goto("/settings/webhooks");
    const name = uniqueName("hook");
    await other.locator("form[hx-post='/settings/webhooks/in'] input[name=name]").fill(name);
    await other.keyboard.press("Enter");
    await expect(other.locator("#wh-in-list")).toContainText(name);
    const row = page.locator("#wh-in-list li", { hasText: name });
    await expect(row).toBeVisible(soon);
    await expect(page.locator("#wh-in-n")).toHaveText(await other.locator("#wh-in-n").innerText());
    await expect(page.locator("#wh-name")).toBeFocused();
    await expect(page.locator("#wh-name")).toHaveValue("half");
    page.on("dialog", (d) => d.accept());
    await row.getByRole("button", { name: /^Delete/ }).click();
    await expect(other.locator("#wh-in-list")).not.toContainText(name, soon);
    await other.close();
  });

  test("profile: a vault that enrols, and the code shown once stays", async ({ page, request }) => {
    await opened(page, "/profile");
    const name = machineName("v").slice(0, 30);
    await page.locator("#vaults input[name=name]").fill(name);
    await page.keyboard.press("Enter");
    const cmd = page.locator("#vault-enroll-cmd");
    const text = await cmd.innerText();
    await expect(page.locator(`#vault-${name}`)).toBeVisible();
    const refreshed = page.waitForResponse((r) => r.url().endsWith("/profile/vaults"));
    await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("settings-list-vaults")));
    await refreshed;
    await expect(cmd).toHaveText(text);
    const row = page.locator(`#vault-${name}`);
    const enrolled = await request.post("/api/vaults/enroll", { data: { code: /enroll (\S+)/.exec(text)![1] } });
    expect(enrolled.ok()).toBeTruthy();
    const { token } = await enrolled.json();
    const beat = await request.post("/api/vaults/heartbeat", { headers: { "X-Vault-Token": token }, data: { base_url: "https://files.example.com", version: "0.1.0", healthy: true, files: 7 } });
    expect(beat.ok(), await beat.text()).toBeTruthy();
    await expect(row).toContainText("7 files", soon);
    await expect(row).toContainText("files.example.com");
    await expect(cmd, "the code shown once stays").toHaveText(text);
  });

  test("tokens: a refresh waits for a press, keeps its error, and a row that goes leaves the focus", async ({ page }) => {
    page.on("dialog", (d) => d.accept());
    await opened(page, "/settings/tokens");
    const made = await createToken(page, uniqueName("tok"));
    const button = page.locator(`#token-del-${made.id}`);
    await expect(button).toBeVisible(soon);
    await page.waitForTimeout(1_000); // the push of the new token is over
    const push = () => page.evaluate(() => document.body.dispatchEvent(new CustomEvent("settings-list-tokens")));
    const listAnswer = () => page.waitForResponse((r) => r.request().method() === "GET" && r.url().endsWith("/settings/tokens"));

    let refuse = () => {};
    const held = new Promise<void>((r) => (refuse = r));
    await page.route(`**/settings/tokens/${made.id}`, async (r) => {
      await held;
      await r.fulfill({ status: 500, headers: { "X-Error": "not+now" }, body: "" });
    });
    await button.focus();
    await page.keyboard.press("Enter");
    const during = listAnswer();
    await push();
    await during;
    const after = listAnswer(); // the refresh that waited
    refuse();
    const said = page.locator(".t-form-error", { hasText: "not now" });
    await expect(said).toBeVisible();
    await after;
    await page.waitForTimeout(300);
    await expect(said, "the refresh does not take the error away").toBeVisible();

    // A refresh that failed says so until the next good one.
    await page.route("**/settings/tokens", (r) => r.fulfill({ status: 500, headers: { "X-Error": "boom" }, body: "" }));
    await push();
    const boom = page.locator(".t-form-error", { hasText: "boom" });
    await expect(boom.first()).toBeVisible();
    await page.unroute("**/settings/tokens");
    await push();
    await expect(boom).toHaveCount(0);
    await expect(said).toBeVisible();

    await button.focus();
    await page.evaluate((id) => fetch(`/api/tokens/${id}`, { method: "DELETE" }), made.id);
    await expect(page.locator(`#token-${made.id}`)).toHaveCount(0, soon);
    await expect(page.locator("#tokens-h")).toBeFocused();
    await page.locator("#tokens-revoked").focus();
    const last = listAnswer();
    await push();
    await last;
    await page.waitForTimeout(300);
    await expect(page.locator("#tokens-revoked")).toBeFocused();
  });

  test("the live lists leave the keyboard where it is", async ({ page, request }) => {
    test.setTimeout(90_000);
    const id = await pairMachineAPI(request, machineName("desk"), undefined, { version: "test" });
    try {
      await expectPushKeepsCursor(page, "/settings/runners", ["#runner-code", `#runner-revoke-${id}`]);
      await expectPushKeepsCursor(page, "/settings/access", ["#access-code-in", "[id^=session-revoke-]"]);
      await expectPushKeepsCursor(page, "/settings/webhooks", ["#wh-name", "#wh-url"]);
      await expectPushKeepsCursor(page, "/profile", ["#vaults input[name=name]"]);
    } finally {
      await revokeMachineAPI(request, id).catch(() => undefined);
    }
  });
});
