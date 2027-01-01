// covers: internal/webhook internal/push/views static/js/push.js
import { createHash } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { expect, test } from "./user";
import { uniqueName } from "./helpers";

// "Send test" in the settings gets its result from the event stream. Here the
// stream never opens, so the page has to ask by itself.
async function withoutStream(page: Page): Promise<void> {
  await page.clock.install();
  await page.route("**/events/stream?*", (r) => r.abort());
}

// answers replies to the status requests: "running" until ready() is called.
async function answers(page: Page, url: string, running: number, done: { body: string; contentType: string }) {
  const state = { asked: 0, ready: false };
  await page.route(url, async (r) => {
    state.asked++;
    await r.fulfill(state.ready ? { status: 200, ...done } : { status: running });
  });
  return state;
}

// needsWebhooks skips a test on a hub that has them switched off.
async function needsWebhooks(request: APIRequestContext): Promise<void> {
  const resp = await request.get("/settings/webhooks");
  test.skip(resp.status() === 404, "This hub has no valid ENCRYPTION_KEY, so no webhooks");
  expect(resp.status()).toBe(200);
}

// sendTest presses "Send test" of a webhook. The hub sends it from a workflow.
async function sendTest(page: Page, row: Locator): Promise<void> {
  const answer = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/test"));
  await row.getByRole("button", { name: "Send test" }).click();
  const resp = await answer;
  test.skip(resp.status() === 409, "This hub has no Temporal, so no webhook tests");
  expect(resp.status()).toBe(200);
}

test.describe("A settings test ends without the event stream", () => {
  test("webhook: the row gets the result", async ({ page, request }) => {
    await needsWebhooks(request);
    await withoutStream(page);
    const status = await answers(page, "**/settings/webhooks/out/*/test/*", 204, {
      contentType: "text/html",
      body: "<p>last · delivered ping</p>",
    });
    const name = uniqueName("Hook");
    await page.goto("/settings/webhooks");
    await page.locator("#wh-name").fill(name);
    await page.locator("#wh-url").fill("https://example.com/hook");
    await page.getByRole("button", { name: "Add webhook" }).click();
    const row = page.locator("li.t-wh", { hasText: name });
    await expect(row).toBeVisible();
    await page.goto("/settings/webhooks"); // a fresh page: htmx has wired the new row
    try {
      await sendTest(page, row);
      await expect.poll(() => status.asked).toBe(1);
      await expect(row.getByRole("status")).toHaveText("sending test…");
      status.ready = true;
      await page.clock.runFor(100_000);
      expect(status.asked, "no busy polling").toBe(1);
      await page.clock.runFor(30_000);
      await expect(row.getByRole("status")).toHaveText("last · delivered ping");
      // Without the stream the list itself is read again every 5 minutes. Only
      // this page's clock runs fast: the hub is still sending the test, and its
      // list would rightly show the row as waiting. So the list stays as it is.
      await page.route("**/settings/webhooks", (r) => r.fulfill({ status: 204 }));
      await page.clock.runFor(300_000);
      expect(status.asked, "a finished test asks no more").toBe(2);
    } finally {
      const id = (await row.getByRole("status").getAttribute("id"))!.replace("wh-last-", "");
      await page.request.delete(`/settings/webhooks/out/${id}`);
    }
  });

  // The panel's own markup needs push keys on the server, so a small copy of
  // it is served here; the script is the real one.
  const key = "0123456789abcdef01234567";
  const endpoint = "https://push.example.com/device";
  async function pushPanel(page: Page) {
    await withoutStream(page);
    await page.addInitScript((ep) => {
      Object.defineProperty(Notification, "permission", { get: () => "granted" });
      PushManager.prototype.getSubscription = async () => ({ endpoint: ep }) as PushSubscription;
    }, endpoint);
    const hash = createHash("sha256").update(endpoint).digest("hex");
    await page.route("**/push/panel", (r) =>
      r.fulfill({
        contentType: "text/html",
        body: `<section class="t-panel" id="push-panel" data-push data-push-key="" data-push-pending="${key}">
          <h2 id="push-h" tabindex="-1">Push</h2><span data-push-state></span><span data-push-on hidden></span><span data-push-off hidden></span>
          <span data-push-test hidden><button data-push-action="test">Send test</button></span>
          <p data-push-msg></p><p data-push-unsupported hidden></p>
          <ul><li data-push-hash="${hash}"><span data-push-here hidden></span></li></ul>
          <script src="/static/js/push.js"></script></section>`,
      })
    );
    const status = await answers(page, `**/push/test/${key}`, 202, {
      contentType: "application/json",
      body: JSON.stringify({ text: "last test: Sent to 1 device · 2026-12-22 15:04 UTC", sent: 1, gone: 0, failed: false }),
    });
    await page.goto("/profile");
    await expect.poll(() => status.asked).toBe(1);
    await expect(page.locator("[data-push-msg]")).toHaveText("Sending test…");
    return status;
  }

  test("push: a stored result is shown, not a failure", async ({ page }) => {
    const status = await pushPanel(page);
    status.ready = true;
    await page.clock.runFor(190_000);
    await expect(page.locator("[data-push-msg]")).toHaveText("last test: Sent to 1 device · 2026-12-22 15:04 UTC");
  });

  test("push: a test without a result says so", async ({ page }) => {
    await pushPanel(page);
    await page.clock.runFor(190_000);
    await expect(page.locator("[data-push-msg]")).toHaveText("No result came back. Try again.");
    await expect(page.getByRole("button", { name: "Send test" })).toBeEnabled();
  });

  test("push: a failed press says why and keeps the focus", async ({ page }) => {
    const status = await pushPanel(page);
    status.ready = true;
    await page.clock.runFor(190_000);
    const button = page.getByRole("button", { name: "Send test" });
    const message = page.locator("[data-push-msg]");
    await page.route("**/push/test", (r) => r.abort());
    await button.focus();
    await page.keyboard.press("Enter");
    await expect(message).toHaveText("No answer from the server. The test may not have been sent: try again.");
    await expect(button).toBeFocused();
    await page.unroute("**/push/test");
    await page.route("**/push/test", (r) =>
      r.fulfill({ status: 422, contentType: "application/json", body: JSON.stringify({ error: { message: "no device yet" } }) })
    );
    await page.keyboard.press("Enter");
    await expect(message).toHaveText("no device yet");
  });

  test("webhook: a failed check leaves no RETRY behind", async ({ page, request }) => {
    await needsWebhooks(request);
    await withoutStream(page);
    let asked = 0;
    await page.route("**/settings/webhooks/out/*/test/*", (r) => {
      asked++;
      return asked === 1 ? r.abort() : r.fulfill({ status: 204 });
    });
    const name = uniqueName("Hook");
    await page.goto("/settings/webhooks");
    await page.locator("#wh-name").fill(name);
    await page.locator("#wh-url").fill("https://example.com/hook");
    await page.getByRole("button", { name: "Add webhook" }).click();
    const row = page.locator("li.t-wh", { hasText: name });
    await expect(row).toBeVisible();
    await page.goto("/settings/webhooks");
    try {
      await sendTest(page, row);
      await row.getByRole("button", { name: "RETRY" }).click();
      await expect(row.getByRole("status")).toHaveText("sending test…");
    } finally {
      const id = (await row.getByRole("status").getAttribute("id"))!.replace("wh-last-", "");
      await page.request.delete(`/settings/webhooks/out/${id}`);
    }
  });

  test("push: a server that restarts does not end the wait", async ({ page }) => {
    await pushPanel(page);
    const message = page.locator("[data-push-msg]");
    let status = 502;
    await page.route(`**/push/test/${key}`, (r) => r.fulfill({ status, body: "" }));
    const again = () => page.evaluate(() => document.body.dispatchEvent(new Event("settings-test-ready")));
    await again();
    await expect(message).toContainText("The server does not answer now");
    status = 202;
    await page.clock.runFor(3_000); // it asks again by itself
    await expect(message).toHaveText("Sending test…");
  });

  test("webhook: two tests at once free both buttons, an error leaves the row readable", async ({ page, request }) => {
    await needsWebhooks(request);
    await withoutStream(page);
    const names = [uniqueName("Hook"), uniqueName("Hook")];
    await page.goto("/settings/webhooks");
    for (const name of names) {
      await page.locator("#wh-name").fill(name);
      await page.locator("#wh-url").fill("https://example.com/hook");
      await page.getByRole("button", { name: "Add webhook" }).click();
      await expect(page.locator("li.t-wh", { hasText: name })).toBeVisible();
    }
    await page.goto("/settings/webhooks");
    const rows = names.map((name) => page.locator("li.t-wh", { hasText: name }));
    const button = (i: number) => rows[i].getByRole("button", { name: "Send test" });
    try {
      let open = () => {};
      const gate = new Promise<void>((ok) => (open = ok));
      await page.route("**/settings/webhooks/out/*/test", async (r) => {
        await gate;
        await r.abort();
      });
      await button(0).click();
      await button(1).click();
      await expect(button(1)).toHaveAttribute("aria-busy", "true");
      open();
      for (const i of [0, 1]) {
        await expect(button(i)).not.toHaveAttribute("aria-busy", "true");
        await expect(rows[i].getByRole("alert")).toContainText("No answer from the server");
      }
      for (const [width, text] of [[768, 200], [1024, 200], [1400, 300]]) {
        await page.setViewportSize({ width, height: 900 });
        const box = await rows[0].locator("> div").first().boundingBox();
        expect(box!.width, `text column at ${width}`).toBeGreaterThan(text);
      }
    } finally {
      for (const row of rows) {
        const id = (await row.getByRole("status").getAttribute("id"))!.replace("wh-last-", "");
        await page.request.delete(`/settings/webhooks/out/${id}`);
      }
    }
  });
});
