// covers: internal/runner/views/session_approvals* static/js/handlers.js
import type { Page } from "@playwright/test";
import { expect, test } from "./user";

// Two requests wait on the page of a session. The panel is a copy of its forms and the
// test answers for the hub: what is tested is the script around them.
const form = (id: string, sent: boolean) => `<form id="approval-${id}" hx-post="/runner-sessions/demo/approvals"
  hx-target="#runner-session-approvals" hx-swap="outerHTML" hx-disabled-elt="find button" data-say-unsent>
  <input type="hidden" name="handle" value="${id}">${sent ? "<p>Sent.</p>" : `<button id="allow-${id}" name="decision" value="allow">Allow once</button>
  <button id="deny-${id}" name="decision" value="deny">Deny</button>`}</form>`;
const live = (cards: string) => `<section id="runner-session" hx-get="/runner-sessions/demo" hx-vals='{"cards":"${cards}"}' hx-trigger="fresh-refresh" hx-swap="outerHTML"></section>`;
const panel = (sent: string[]) => `<section id="runner-session-approvals"><div class="t-h">Approvals</div>${["a", "b"].map((id) => form(id, sent.includes(id))).join("")}</section><a id="away" href="/today" hx-boost="true">Today</a>`;

async function open(page: Page, shown = panel([])): Promise<void> {
  await page.goto("/settings");
  await page.evaluate((html) => {
    const main = document.querySelector("main")!;
    main.innerHTML = html;
    (window as unknown as { htmx: { process(e: Element): void } }).htmx.process(main);
  }, shown + live("old"));
}

for (const lost of [false, true]) {
  test(`the other request waits until ${lost ? "a lost" : "the first"} answer is back`, async ({ page }) => {
    let pass = () => {};
    const held = new Promise<void>((done) => (pass = done));
    const sent: string[] = [];
    await page.route("**/runner-sessions/demo/approvals", async (r) => {
      sent.push(new URLSearchParams(r.request().postData() ?? "").get("handle") ?? "");
      await held;
      await (lost ? r.abort("connectionreset") : r.fulfill({ contentType: "text/html", body: panel(sent) }));
    });
    await open(page);
    await page.locator("#allow-a").click();
    await expect(page.locator("#allow-b")).toBeDisabled();
    await expect(page.locator("#deny-b")).toBeDisabled();
    await expect(page.locator("#deny-a")).toBeDisabled();
    await page.locator("#allow-b").click({ force: true });
    await page.locator("#deny-a").click({ force: true });
    pass();

    await expect(page.locator("#approval-a")).toContainText(lost ? "No answer from the server" : "Sent.");
    await expect(page.locator("#allow-b")).toBeEnabled();
    if (lost) await expect(page.locator("#deny-a")).toBeEnabled();
    expect(sent).toEqual(["a"]);
    if (lost) return;
    await page.waitForTimeout(700); // taps right after a redraw are ignored
    await page.locator("#deny-b").click();
    await expect(page.locator("#approval-b")).toContainText("Sent.");
    expect(sent).toEqual(["a", "b"]);
  });
}

test("the buttons work after leaving during an answer and coming back", async ({ page }) => {
  await page.route("**/runner-sessions/demo/approvals", () => {}); // never answered
  await open(page);
  await page.locator("#allow-a").click();
  await expect(page.locator("#allow-b")).toBeDisabled();
  await page.locator("#away").click();
  await expect(page).toHaveURL(/\/today$/);
  await page.goBack();
  await expect(page.locator("#allow-b")).toBeEnabled();
  await expect(page.locator("#deny-a")).toBeEnabled();
});

// A live update carries a third request and the first two again, with buttons that work.
for (const lost of [false, true]) {
  test(`a live update waits for ${lost ? "a lost" : "the"} answer`, async ({ page }) => {
    let pass = () => {};
    const held = new Promise<void>((done) => (pass = done));
    let posts = 0;
    const asked: string[] = [];
    const now = `<section id="runner-session-approvals" hx-swap-oob="outerHTML"><div class="t-h">Approvals</div>${["a", "b", "c"].map((id) => form(id, !lost && id === "a")).join("")}</section>`;
    await page.route("**/runner-sessions/demo/approvals", async (r) => {
      posts++;
      await held;
      await (lost ? r.abort("connectionreset") : r.fulfill({ contentType: "text/html", body: panel(["a"]) }));
    });
    await page.route("**/runner-sessions/demo?*", (r) => {
      const cards = new URL(r.request().url()).searchParams.get("cards") ?? "none";
      asked.push(cards);
      return r.fulfill({ contentType: "text/html", body: live("new") + (cards === "new" ? "" : now) });
    });
    await open(page);
    await page.locator("#allow-a").click();
    await page.locator("#runner-session").dispatchEvent("fresh-refresh");
    await expect(page.locator("#runner-session")).toHaveAttribute("hx-vals", /new/);
    await expect(page.locator("#allow-c")).toHaveCount(0);
    await expect(page.locator("#allow-b")).toBeDisabled();
    await page.locator("#allow-b").dispatchEvent("click");
    pass();

    await expect(page.locator("#allow-c")).toBeEnabled();
    await expect(page.locator("#approval-a")).toContainText(lost ? "No answer from the server" : "Sent.");
    await expect(page.locator("#allow-b")).toBeEnabled();
    expect(posts).toBe(1);
    expect(asked).toEqual(["old", ""]);
  });
}

// The hub refuses an answer with 200 and a word in the panel: in the card, or below the head
// when the card is gone. The update that was held back, and the next one, know nothing of it.
for (const [name, first, later] of [
  ["its card stays", ["a", "b"], ["a", "b", "c"]],
  ["its card is gone already", ["b"], ["b", "c"]],
  ["its card goes with the update", ["a", "b"], ["b", "c"]],
] as const) {
  test(`a refusal stays through a live update: ${name}`, async ({ page }) => {
    let pass = () => {};
    const held = new Promise<void>((done) => (pass = done));
    const word = '<p id="allow-a" class="t-form-error" role="alert" tabindex="-1">Already answered on another device</p>';
    const cards = (ids: readonly string[], said: boolean) => ids.map((id) => form(id, id === "a").replace("</form>", said && id === "a" ? word + "</form>" : "</form>")).join("");
    const head = '<div class="t-h">Approvals</div>';
    await page.route("**/runner-sessions/demo/approvals", async (r) => {
      await held;
      const top = (first as readonly string[]).includes("a") ? "" : word;
      await r.fulfill({ contentType: "text/html", body: `<section id="runner-session-approvals">${head}${top}${cards(first, true)}</section>` });
    });
    let updates = 0;
    await page.route("**/runner-sessions/demo?*", (r) =>
      r.fulfill({ contentType: "text/html", body: live(`new${++updates}`) + `<section id="runner-session-approvals" hx-swap-oob="outerHTML">${head}${cards(later, false)}</section>` }));
    await open(page);
    await page.locator("#allow-a").click();
    await page.locator("#runner-session").dispatchEvent("fresh-refresh");
    await expect(page.locator("#runner-session")).toHaveAttribute("hx-vals", /new1/);
    pass();

    await expect(page.locator("#allow-c")).toBeEnabled();
    const said = page.locator("#runner-session-approvals .t-form-error");
    await expect(said).toHaveText("Already answered on another device");
    if ((later as readonly string[]).includes("a")) await expect(page.locator("#approval-a .t-form-error")).toHaveCount(1);
    await page.locator("#runner-session").dispatchEvent("fresh-refresh");
    await expect(page.locator("#runner-session")).toHaveAttribute("hx-vals", /new3/);
    await expect(said).toHaveCount(1);
  });
}

// Retry stands in the same panel and is refused or lost in the same way.
for (const lost of [false, true]) {
  test(`${lost ? "no answer" : "a refusal"} to Retry stays through a live update`, async ({ page }) => {
    let pass = () => {};
    const held = new Promise<void>((done) => (pass = done));
    const retry = (said: string) => `<section id="runner-session-approvals"OOB><div class="t-h">Approvals</div><form id="approvals-retry" hx-post="/runner-sessions/demo/retry"
      hx-target="#runner-session-approvals" hx-swap="outerHTML" hx-disabled-elt="find button" data-say-unsent>${said}<button id="approvals-retry-button">Retry</button></form></section>`;
    await page.route("**/runner-sessions/demo/retry", async (r) => {
      await held;
      await (lost ? r.abort("connectionreset") : r.fulfill({ contentType: "text/html", body: retry('<p class="t-form-error" role="alert">The machine is away</p>').replace("OOB", "") }));
    });
    let updates = 0;
    await page.route("**/runner-sessions/demo?*", (r) =>
      r.fulfill({ contentType: "text/html", body: live(`new${++updates}`) + retry("").replace("OOB", ' hx-swap-oob="outerHTML"') }));
    await open(page, retry("").replace("OOB", ""));
    await page.locator("#approvals-retry-button").click();
    await page.locator("#runner-session").dispatchEvent("fresh-refresh");
    await expect(page.locator("#runner-session")).toHaveAttribute("hx-vals", /new1/);
    pass();
    await expect(page.locator("#runner-session")).toHaveAttribute("hx-vals", /new2/);
    await expect(page.locator("#approvals-retry .t-form-error")).toHaveText(lost ? /No answer from the server/ : "The machine is away");
    await expect(page.locator("#approvals-retry-button")).toBeEnabled();
  });
}
