// covers: internal/runner/views/runners* internal/runner/views/defaults* internal/runner/views/logins* internal/runner/views/folders* internal/runner/views/danger* internal/runner/views/limits* internal/apitoken/views internal/access/views internal/webhook internal/runsecret/views static/js/handlers.js internal/auth/views/profile* internal/auth/views/vaults.go
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import { cleanupTestProjects, createProjectAPI, deleteProjectAPI, inTheme, pairMachineAPI, revokeMachineAPI, uniqueName } from "./helpers";

// A settings page has several forms. An action in one part of it, and the refresh
// of a list that changed, must not drop what is typed in another part, and must
// leave the keyboard where it was.

const draft = "half a sentence";

// openRunners opens Settings, Runners with its folded forms open.
async function openRunners(page: Page, query = ""): Promise<void> {
  await page.goto("/settings/runners" + query);
  for (const fold of ["#defaults-fold", "#endpoints-fold"]) await page.locator(`${fold} > summary`).click();
}

// refreshRunners does what a push about the runners does, and waits for the list.
async function refreshRunners(page: Page): Promise<void> {
  const answer = page.waitForResponse((r) => r.url().endsWith("/settings/runners/panel"));
  await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("settings-list-runners")));
  await answer;
  await page.waitForTimeout(300); // the swap and its focus
}

// post sends a form the way the page does: the hub takes some only from itself.
async function post(page: Page, url: string, form: Record<string, string>): Promise<void> {
  const status = await page.evaluate(
    async ([u, f]) => (await fetch(u as string, { method: "POST", headers: { "HX-Request": "true" }, body: new URLSearchParams(f as Record<string, string>) })).status,
    [url, form] as const
  );
  expect(status, `POST ${url}`).toBe(200);
}

// press uses the button from the keyboard and waits for the answer.
async function press(page: Page, name: RegExp): Promise<void> {
  const button = page.locator("main").getByRole("button", { name }).first();
  const answer = page.waitForResponse((r) => ["POST", "DELETE"].includes(r.request().method()) && r.url().includes("/settings/") || r.url().includes("/profile/"));
  await button.focus();
  await page.keyboard.press("Enter");
  expect((await answer).status()).toBe(200);
}

// One login more than the default one, and one run folder.
const report = {
  profiles: [{ name: "main", exists: true, default: true }, { name: "work", exists: true }],
  folders: [{ path: "/tmp/runs/demo-1", taskKey: "DEMO-1", repo: "acme/app", state: "clean" }],
};

// The lines under a label and under its field are one line across the form.
test("runners: the labels of the run defaults are as high as their rows", async ({ page, request }, info) => {
  await cleanupTestProjects(request);
  const projectId = await createProjectAPI(request, uniqueName("Set"));
  try {
    await openRunners(page);
    const labels = page.locator("#defaults-fold form > :is(label, .t-kv-l)");
    expect(await labels.count()).toBeGreaterThan(8);
    for (const width of [375, 768, 1280]) {
      await page.setViewportSize({ width, height: 2400 }); // the whole form in one picture
      const off = await labels.evaluateAll((all) => all.flatMap((label) => {
        const a = label.getBoundingClientRect(), b = label.nextElementSibling!.getBoundingClientRect();
        const lines = Math.abs(a.bottom - b.bottom) < 1 && Math.abs(a.top - b.top) < 1;
        return lines && label.scrollWidth <= label.clientWidth && label.scrollHeight <= label.clientHeight ? [] : [label.textContent];
      }));
      expect(off, `labels that do not fill their row at ${width} px`).toEqual([]);
      for (const theme of ["light", "dark"] as const) {
        await inTheme(page, theme, () => page.locator("#defaults-fold form").screenshot({ path: info.outputPath(`run-defaults-${width}-${theme}.png`) }));
      }
    }
  } finally {
    await deleteProjectAPI(request, projectId);
  }
});

test.describe("Settings forms keep what is typed", () => {
  test.beforeAll(async ({ request }) => cleanupTestProjects(request));
  test.beforeEach(async ({ page }) => {
    page.on("dialog", (d) => d.accept());
  });

  test("runners: other parts and a refresh leave the typed text alone", async ({ page, request }) => {
    test.setTimeout(60_000);
    const projectId = await createProjectAPI(request, uniqueName("Set"));
    const machine = uniqueName("alpha").toLowerCase().replace(/[^a-z0-9-]/g, "-");
    const id = await pairMachineAPI(request, machine, undefined, report);
    // An only machine is "your computer" by itself: with two there is a choice.
    const other = await pairMachineAPI(request, uniqueName("beta").toLowerCase().replace(/[^a-z0-9-]/g, "-"));
    const row = page.locator("#runners-part li.t-wh", { hasText: machine });
    try {
      await openRunners(page);
      const rules = page.locator("#df-rules");
      await rules.fill(draft);

      // The next button works from the moment the focus is on the line before it.
      await row.locator(`#runner-mine-${id}`).waitFor();
      await page.evaluate((button) => document.addEventListener("focusin", function first(e) {
        if (!(e.target as Element).matches("[data-testid=runner-default-pending]")) return;
        document.removeEventListener("focusin", first);
        document.getElementById(button)!.focus();
        document.getElementById(button)!.click();
      }), `runner-mine-${id}`);
      const mine = page.waitForResponse((r) => r.url().endsWith(`/settings/runners/${id}/mine`), { timeout: 5_000 });
      await press(page, new RegExp(`^Make work .* of ${machine}$`));
      expect((await mine).status()).toBe(200);
      await expect(page.locator(`#runner-mine-${id}`)).toBeFocused();
      await page.locator("#runner-code").fill("ABCD-EFGH");
      await page.keyboard.press("Enter");
      await expect(page.locator("#pair-part .t-form-error")).toBeVisible(); // no such code, or too many tries
      await expect(rules).toHaveValue(draft);

      const pushed = page.waitForResponse((r) => r.url().endsWith("/settings/runners/panel"));
      await press(page, /^Remove folder of DEMO-1$/);
      await expect(row.getByTestId("folder-asked")).toContainText("removal requested just now");
      await expect(row.getByRole("button", { name: "Remove folder of DEMO-1" }), "the keyboard stays on the button").toBeFocused();
      await pushed; // this change refreshes the list too
      await page.waitForTimeout(300); // the swap and its focus
      const size = page.viewportSize()!;
      await page.setViewportSize({ width: 390, height: 844 });
      const pending = row.getByTestId("runner-default-pending");
      await pending.evaluate((el) => { el.scrollIntoView({ block: "center" }); el.focus(); });
      // While the top of the list is on the screen new lines may show there.
      await page.evaluate(() => scrollBy({ top: Math.max(0, document.getElementById("runners-part")!.getBoundingClientRect().top), behavior: "instant" }));
      expect(await page.evaluate(() => document.getElementById("runners-part")!.getBoundingClientRect().top), "the list starts under the top bar").toBeLessThan(50);
      const top = async () => (await pending.boundingBox())!.y;
      const was = await top();
      await refreshRunners(page);
      expect(Math.abs((await top()) - was), "the refresh does not move the page").toBeLessThan(5);
      await expect(pending).toBeFocused();
      await page.setViewportSize(size);
      await rules.click();
      await page.keyboard.press("End");
      await refreshRunners(page);
      await refreshRunners(page);
      await page.keyboard.type(" more");
      await expect(rules).toBeFocused();
      await expect(rules).toHaveValue(draft + " more");

      await press(page, new RegExp(`^Revoke runner ${machine}`));
      await expect(page.locator("#runners-part")).toContainText("Runner revoked.");
      await expect(page.locator("#runners-h, [id^=runner-revoke-]").and(page.locator(":focus"))).toHaveCount(1);
      await expect(rules).toHaveValue(draft + " more");
    } finally {
      await revokeMachineAPI(request, id).catch(() => undefined);
      await revokeMachineAPI(request, other).catch(() => undefined);
      await deleteProjectAPI(request, projectId);
    }
  });

  test("runners: a refresh leaves the page where the person is, on a phone", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Set"));
    const names = ["older", "newer"].map((n) => uniqueName(n).toLowerCase().replace(/[^a-z0-9-]/g, "-"));
    const ids: string[] = [];
    try {
      for (const name of names) ids.push(await pairMachineAPI(request, name, undefined, report));
      await page.setViewportSize({ width: 390, height: 844 });
      await openRunners(page);
      const row = (i: number) => page.locator(`#runner-row-${ids[i]}`);
      await row(0).getByRole("button", { name: "Remove folder of DEMO-1" }).click();
      await refreshRunners(page);
      const login = row(1).getByRole("button", { name: /^Make work / });
      await login.evaluate((el) => el.scrollIntoView({ block: "center" }));
      await login.click();
      const pending = row(1).getByTestId("runner-default-pending");
      await expect(pending).toBeFocused();
      await page.waitForTimeout(300);
      const was = (await pending.boundingBox())!.y;
      await refreshRunners(page);
      await refreshRunners(page);
      expect(Math.abs((await pending.boundingBox())!.y - was), "the pressed row stays in sight").toBeLessThan(5);

      // A refused field is shown once; after that the person scrolls freely.
      await page.locator("#df-approvals").fill("maybe Bash");
      await page.locator("#df-save").click();
      await expect(page.locator("#df-approvals")).toBeFocused();
      await page.evaluate(() => scrollBy({ top: 450, behavior: "instant" }));
      const at = await page.evaluate(() => scrollY);
      await refreshRunners(page);
      await refreshRunners(page);
      expect(await page.evaluate(() => scrollY)).toBe(at);
    } finally {
      for (const id of ids) await revokeMachineAPI(request, id).catch(() => undefined);
      await deleteProjectAPI(request, projectId);
    }
  });

  test("run defaults: what is typed for one project never lands in another", async ({ page, request }) => {
    // The plan of the test user has one project, so the other one is only an option in the list.
    const id = await createProjectAPI(request, uniqueName("Set"));
    await page.setViewportSize({ width: 390, height: 844 });
    try {
      await openRunners(page);
      const project = page.locator("#df-project");
      const rules = page.locator("#df-rules");
      const own = await project.inputValue();
      await post(page, "/settings/runners/defaults", { project: own, mode: "test" });
      await openRunners(page);
      await rules.fill(draft);
      await page.locator("#df-mode").selectOption("hands-on");
      await project.evaluate((el: HTMLSelectElement) => el.add(new Option("OTHER", "OTHER")));

      // The values of the picked project do not come: the form is still that of the first.
      await page.route("**/settings/runners/panel?project=*", (r) => r.abort());
      await project.selectOption("OTHER");
      await expect(page.locator("#defaults-part .t-form-error")).toContainText("No answer from the server");
      await expect(project).toHaveValue(own);
      // In the middle of the screen: under the sticky bar Playwright would scroll the page itself to press it.
      await page.locator("#df-clear-" + own).evaluate((el) => el.scrollIntoView({ block: "center" }));
      const top = () => page.locator("#defaults-part").evaluate((el) => el.getBoundingClientRect().top);
      const before = await top();
      await page.locator("#df-clear-" + own).click(); // by pointer: the keyboard focus would go on to the heading
      await expect(page.locator("#df-clear-" + own)).toHaveCount(0);
      expect(Math.abs((await top()) - before), "the page stays where it was").toBeLessThan(50);
      await expect(project, "the project and the text belong together").toHaveValue(own);
      await expect(rules).toHaveValue(draft);
      await expect(page.locator("#df-mode")).toHaveValue("hands-on");

      await page.locator("#df-approvals").fill("maybe Bash");
      await page.locator("#df-save").focus();
      await page.keyboard.press("Enter");
      await expect(page.locator("#df-approvals"), "the focus goes to the mistake").toBeFocused();
      await expect(rules).toHaveValue(draft);
      await expect(page.locator("#df-mode"), "a refused save keeps the choice").toHaveValue("hands-on");
      await page.locator("#df-approvals").fill("");
      await page.locator("#df-save").click();
      await expect(page.getByRole("status").filter({ hasText: "Run defaults saved." })).toBeInViewport();
    } finally {
      await deleteProjectAPI(request, id);
    }
  });

  test("run defaults: picking another project asks before it drops the text, and Save waits for it", async ({ page, request }) => {
    const id = await createProjectAPI(request, uniqueName("Set"));
    try {
      await openRunners(page);
      const project = page.locator("#df-project");
      const rules = page.locator("#df-rules");
      const own = await project.inputValue();
      await project.evaluate((el: HTMLSelectElement) => el.add(new Option("OTHER", "OTHER")));
      let asked = 0;
      page.removeAllListeners("dialog");
      page.once("dialog", (d) => { asked++; void d.dismiss(); });
      await rules.fill(draft);
      await project.selectOption("OTHER");
      await expect(project, "no: the form stays with its project").toHaveValue(own);
      await expect(rules).toHaveValue(draft);
      expect(asked).toBe(1);

      // The values do not come: the select goes back, the text stays, the form says why.
      await page.route("**/settings/runners/panel?project=*", (r) => r.abort());
      page.once("dialog", (d) => { asked++; void d.accept(); });
      await project.selectOption("OTHER");
      await expect(page.locator("#run-defaults [role=alert]")).toContainText("No answer from the server");
      await expect(project).toHaveValue(own);
      await expect(rules).toHaveValue(draft);
      await project.dispatchEvent("change"); // its own project again
      await expect(rules).toHaveValue(draft);
      expect(asked).toBe(2);
      await page.unroute("**/settings/runners/panel?project=*");

      let go = () => {};
      const wait = new Promise<void>((r) => (go = r));
      await page.route("**/settings/runners/panel?project=*", async (r) => { await wait; await r.continue(); });
      page.once("dialog", (d) => { asked++; void d.accept(); });
      await project.selectOption("OTHER");
      await expect(page.locator("#df-save"), "Save waits for the values").toBeDisabled();
      await expect(rules).toBeDisabled();
      go();
      await expect(page.locator("#df-save")).toBeEnabled();
      await expect(rules).toHaveValue("");
      expect(asked).toBe(3);

      // Nothing typed: nothing to ask.
      await project.evaluate((el: HTMLSelectElement) => el.add(new Option("OTHER", "OTHER")));
      const read = page.waitForResponse((r) => r.url().includes("panel?project=OTHER"));
      await project.selectOption("OTHER");
      await read;
      expect(asked).toBe(3);
    } finally {
      await deleteProjectAPI(request, id);
    }
  });

  test("runners: one notice at a time, and the revoked stay listed after an action", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Set"));
    const name = (n: string) => uniqueName(n).toLowerCase().replace(/[^a-z0-9-]/g, "-");
    const gone = await pairMachineAPI(request, name("gone"));
    await revokeMachineAPI(request, gone);
    const id = await pairMachineAPI(request, name("one"), undefined, report);
    const other = await pairMachineAPI(request, name("two"));
    try {
      await openRunners(page, "?revoked=1");
      await page.locator("#df-save").click();
      await expect(page.getByText("Run defaults saved.")).toBeVisible();
      await page.locator(`#runner-revoke-${other}`).click();
      await expect(page.getByText("Runner revoked.")).toBeVisible();
      await expect(page.getByText("Run defaults saved.")).toHaveCount(0);
      await expect(page.locator(`#runner-row-${gone}`)).toBeVisible();
      await expect(page.locator(`#runner-row-${other}`)).toContainText("REVOKED");
      await page.locator("#df-save").click();
      await expect(page.getByText("Run defaults saved.")).toBeVisible();
      await expect(page.getByText("Runner revoked.")).toHaveCount(0);
    } finally {
      await revokeMachineAPI(request, id).catch(() => undefined);
      await revokeMachineAPI(request, other).catch(() => undefined);
      await deleteProjectAPI(request, projectId);
    }
  });

  test("runners: the machines come first on a phone, the long forms are folded", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Set"));
    const name = (n: string) => uniqueName(n).toLowerCase().replace(/[^a-z0-9-]/g, "-");
    const ids = [await pairMachineAPI(request, name("first"), undefined, report), await pairMachineAPI(request, name("second"), undefined, report)];
    try {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto("/settings/runners");
      const row = (await page.locator("#runners-list li[id^=runner-row-]").first().boundingBox())!;
      expect(row.y + row.height, "the whole first row is within two screens").toBeLessThan(2 * 844);
      await expect(page.locator("#df-save")).toBeHidden();
      await expect(page.locator("#ep-save")).toBeHidden();

      // By keyboard; the form stays open after a save and its row shows also when folded.
      await page.locator("#defaults-fold > summary").focus();
      await page.keyboard.press("Enter");
      const own = await page.locator("#df-project").inputValue();
      await page.locator("#df-mode").selectOption("hands-on");
      await page.locator("#df-save").click();
      await expect(page.getByText("Run defaults saved.")).toBeVisible();
      await expect(page.locator("#df-save")).toBeVisible();
      await page.locator("#defaults-fold > summary").click();
      await expect(page.locator("#df-save")).toBeHidden();
      await expect(page.locator("#run-defaults li").filter({ hasText: own }), "the saved row stays").toContainText("mode hands-on");

      // Folded while the save runs: its failure opens it again.
      await page.locator("#defaults-fold > summary").click();
      let go = () => {};
      const wait = new Promise<void>((r) => (go = r));
      await page.route("**/settings/runners/defaults", async (r) => { await wait; await r.abort(); });
      await page.locator("#df-save").click();
      await page.locator("#defaults-fold > summary").click();
      go();
      await expect(page.locator("#defaults-part [role=alert]")).toBeVisible();
      await page.unroute("**/settings/runners/defaults");

      // The list above grows: what is read below it stays, with the focus on nothing or on a button.
      for (const width of [390, 1300]) {
        await page.setViewportSize({ width, height: 844 });
        for (const focus of [false, true]) {
          await openRunners(page);
          const save = page.locator("#df-save");
          await save.evaluate((el) => el.scrollIntoView({ block: "center" }));
          if (focus) await save.evaluate((el) => el.focus({ preventScroll: true }));
          const was = (await save.boundingBox())!.y;
          await page.route("**/settings/runners/panel", async (r) => {
            const answer = await r.fetch();
            await r.fulfill({ response: answer, body: (await answer.text()).replace(/(<li id="runner-row-)/, '<li style="height:300px"></li>$1') });
          });
          await refreshRunners(page);
          await expect(page.locator("#runners-list li[style]")).toHaveCount(1);
          expect(Math.abs((await save.boundingBox())!.y - was), `width ${width}, focus ${focus}`).toBeLessThan(5);
          await page.unroute("**/settings/runners/panel");
        }
      }

      // A link to the defaults opens them, on a fresh page and on this one.
      await page.evaluate(() => { location.hash = "#run-defaults"; });
      await expect(page.locator("#df-project")).toBeInViewport();
      await page.goto("/today");
      await page.goto("/settings/runners#run-defaults");
      await expect(page.locator("#df-project")).toBeInViewport();
      await expect(page.locator("#defaults-h")).toBeInViewport();
    } finally {
      for (const id of ids) await revokeMachineAPI(request, id).catch(() => undefined);
      await deleteProjectAPI(request, projectId);
    }
  });

  test("access: revoking a browser keeps the page, the typed code and the keyboard", async ({ page, playwright, baseURL, user }) => {
    const signIn = async () => {
      const c = await playwright.request.newContext({ baseURL, userAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", storageState: { cookies: [], origins: [] } });
      await c.post("/auth/dev-login", { data: { email: user.email } });
      await c.dispose();
    };
    await signIn();
    await signIn();
    await page.goto("/settings/access");
    await page.evaluate(() => { (window as unknown as { same: boolean }).same = true; });
    await page.locator("#access-code-in").fill("AB");
    const rows = page.getByTestId("session-row");
    const n = await rows.count();
    const revoke = rows.filter({ hasText: "Firefox on Linux" }).first().getByRole("button", { name: /^Revoke/ });
    await page.route("**/auth/sessions/*", (r) => r.abort());
    await revoke.click();
    await expect(page.getByRole("alert").filter({ hasText: "No answer from the server" })).toBeVisible();
    await expect(rows).toHaveCount(n);
    await page.unroute("**/auth/sessions/*");
    // The row goes also when the list cannot be read again.
    await page.route("**/settings/access/lists", (r) => r.abort());
    await revoke.focus();
    await page.keyboard.press("Enter");
    await expect(rows).toHaveCount(n - 1);
    await expect(page.locator("[id^=session-revoke-], #browsers-h").and(page.locator(":focus"))).toHaveCount(1);
    await expect(page.locator("#access-code-in")).toHaveValue("AB");
    expect(await page.evaluate(() => (window as unknown as { same?: boolean }).same)).toBe(true);
  });

  test("tokens: a revoke leaves the name of the new token", async ({ page }) => {
    await page.goto("/settings/tokens");
    const name = uniqueName("tok");
    await post(page, "/settings/tokens", { name, scopes: "tasks:read", actorType: "agent" });
    await page.reload();
    await page.locator("#token-name").fill(draft);
    await page.getByLabel("change", { exact: true }).uncheck();
    await page.getByLabel("me (script)").check();
    await press(page, new RegExp(`^Revoke token ${name}`));
    await expect(page.locator("main li", { hasText: name })).toHaveCount(0);
    await expect(page.locator("#token-name")).toHaveValue(draft);
    await expect(page.getByLabel("read", { exact: true })).toBeChecked();
    await expect(page.getByLabel("change", { exact: true }), "a choice does not go back beside the kept name").not.toBeChecked();
    await expect(page.getByLabel("me (script)")).toBeChecked();
  });

  test("webhooks: one form and a delete leave the other form", async ({ page, request }) => {
    const resp = await request.get("/settings/webhooks");
    test.skip(resp.status() === 404, "This hub has no valid ENCRYPTION_KEY, so no webhooks");
    await page.goto("/settings/webhooks");
    const name = uniqueName("hook");
    await page.locator("#wh-name").fill(draft);
    await page.getByLabel("task.created").uncheck();
    await page.locator("#hk-name").fill(name);
    await page.keyboard.press("Enter");
    await expect(page.locator("main li", { hasText: name })).toBeVisible();
    await expect(page.locator("#wh-name")).toHaveValue(draft);
    await expect(page.locator("#hk-name"), "a sent form is empty again").toHaveValue("");
    await expect(page.getByLabel("task.created")).not.toBeChecked();
    await press(page, new RegExp(`^Delete inbox URL ${name}`));
    await expect(page.locator("main li", { hasText: name })).toHaveCount(0);
    await expect(page.locator("#wh-name")).toHaveValue(draft);
  });

  test("webhooks: a refused form stays as it was filled in", async ({ page, request }) => {
    const resp = await request.get("/settings/webhooks");
    test.skip(resp.status() === 404, "This hub has no valid ENCRYPTION_KEY, so no webhooks");
    await page.goto("/settings/webhooks");
    await page.locator("#wh-name").fill(draft);
    await page.locator("#wh-url").fill("http://example.com/hook");
    await page.getByLabel("task.created").uncheck();
    await page.locator("#wh-url").focus();
    await page.keyboard.press("Enter");
    await expect(page.getByText("webhook URL must be https on a public host")).toBeVisible();
    await expect(page.locator("#wh-name")).toHaveValue(draft);
    await expect(page.locator("#wh-url")).toHaveValue("http://example.com/hook");
    await expect(page.getByLabel("task.created")).not.toBeChecked();
    await expect(page.locator("#wh-url")).toBeFocused();
  });

  test("webhooks: a refused incoming name keeps its field wide on a phone", async ({ page, request }) => {
    const resp = await request.get("/settings/webhooks");
    test.skip(resp.status() === 404, "This hub has no valid ENCRYPTION_KEY, so no webhooks");
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/settings/webhooks");
    const field = page.locator("#hk-name");
    const width = async () => (await field.boundingBox())!.width;
    const before = await width();
    await field.fill("   ");
    await page.keyboard.press("Enter");
    await expect(page.getByText("name must be 1-100 characters")).toBeVisible();
    expect(await width()).toBeGreaterThan(before - 2);
    await expect(field).toBeFocused();
  });

  test("profile: saving and the vault buttons keep the focus", async ({ page }) => {
    await page.goto("/profile");
    await page.locator("#profile-save").focus();
    await page.keyboard.press("Enter");
    await expect(page.locator("#profile-form-container")).toContainText("SAVED");
    await expect(page.locator("#profile-save")).toBeFocused();

    const name = uniqueName("v").toLowerCase();
    await page.locator("#vault-name").fill(name);
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("vault-row").filter({ hasText: name })).toBeVisible();
    await page.locator("#vault-name").fill("next");
    await press(page, new RegExp(`^New enroll code for ${name}`));
    await expect(page.locator(`#vault-code-${name}`)).toBeFocused();
    await press(page, new RegExp(`^Disable ${name}`));
    await expect(page.getByRole("button", { name: `Enable ${name}` })).toBeFocused();
    await expect(page.locator("#vault-name")).toHaveValue("next");
  });
});
