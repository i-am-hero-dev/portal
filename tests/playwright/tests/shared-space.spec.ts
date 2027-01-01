// covers: internal/task/views/comment* internal/task/views/reader.go internal/task/views/activity* internal/tenants/views
import type { Browser, Page } from "@playwright/test";
import { createTaskAPI, inTheme, uniqueName } from "./helpers";
import { expect, test } from "./user";

// person signs in a new user in a browser of their own, with this name.
async function person(browser: Browser, baseURL: string, name: string): Promise<Page> {
  const page = await (await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } })).newPage();
  const signedIn = await page.request.post("/auth/dev-login", { data: { email: `${uniqueName("space")}@example.com`.toLowerCase().replaceAll(" ", "-") } });
  expect(signedIn.ok(), `sign in: ${signedIn.status()}`).toBeTruthy();
  if (name) {
    const named = await page.request.put("/auth/profile", { data: { displayName: name } });
    expect(named.ok(), `name: ${named.status()}`).toBeTruthy();
  }
  return page;
}

test("a comment says you only to the person who wrote it", async ({ browser, baseURL }, info) => {
  const alice = await person(browser, baseURL!, "Alice" + "e".repeat(90));
  const bob = await person(browser, baseURL!, "");

  // Alice makes a space and Bob joins it.
  const space = uniqueName("Space");
  expect((await alice.request.post("/settings/tenants", { form: { name: space } })).ok()).toBeTruthy();
  await alice.goto("/settings/tenants");
  const card = alice.getByTestId("tenant-card").filter({ hasText: space });
  const id = (await card.getByRole("heading").getAttribute("id"))!.replace("tenant-h-", "");
  await card.getByRole("button", { name: /invite link/ }).click();
  const link = new URL((await alice.getByTestId("invite-url").textContent())!);
  await bob.goto(link.pathname + link.search);
  await bob.getByRole("button", { name: "Join" }).click();
  await bob.waitForURL("**/today");
  await alice.request.post("/tenants/switch", { form: { tenant: id } });

  const project = await alice.request.post("/api/projects", { data: { name: uniqueName("Shared") } });
  expect(project.ok(), `project: ${project.status()}`).toBeTruthy();
  const body = await project.json();
  const task = await createTaskAPI(alice.request, body.data?.id ?? body.id, uniqueName("Two readers"));
  await alice.request.post(`/tasks/${task.id}/comments`, { form: { body: "from the owner" } });
  await bob.request.post(`/tasks/${task.id}/comments`, { form: { body: "from the member" } });

  for (const { page, who, own, other, name } of [
    { page: alice, who: "owner", own: "from the owner", other: "from the member", name: "another member" },
    { page: bob, who: "member", own: "from the member", other: "from the owner", name: "Alice" },
  ]) {
    await page.goto(`/tasks/${task.id}`);
    const comments = page.locator("#comment-list .py-2");
    await expect(comments.filter({ hasText: own }).last().locator("span.font-bold")).toHaveText("you");
    await expect(comments.filter({ hasText: other }).last().locator("span.font-bold")).toContainText(name);
    const log = page.locator("#task-sheet");
    await expect(log).toContainText(`commented: ${other}`);
    // A long name leaves room for what the person did.
    const said = log.locator(".t-ev", { hasText: `commented: ${other}` });
    const cut = await said.locator(".t-ev-src").evaluate((el) => el.getBoundingClientRect().width / el.parentElement!.getBoundingClientRect().width);
    expect(cut, `${who}: the name in the log`).toBeLessThan(0.5);
    for (const width of [1400, 390]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `${who} at ${width}`).toBeLessThanOrEqual(width);
      for (const theme of ["light", "dark"] as const) {
        await info.attach(`${who}-${width}-${theme}`, { body: await inTheme(page, theme, () => page.screenshot({ fullPage: true })), contentType: "image/png" });
      }
    }
  }
  await alice.context().close();
  await bob.context().close();
});
