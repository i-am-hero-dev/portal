// covers: internal/task/views internal/gtd/web static/js/app.js
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { expect, test } from "./user";
import { askQuestionAPI, callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, sendHookAPI, uniqueName } from "./helpers";

// A button that removes its row takes the keyboard focus with it. From the
// keyboard the focus goes on to the same button of the next row, after the last
// row to the heading or field of the list. A mouse press or a push moves it nowhere.

type Ctx = { page: Page; request: APIRequestContext; projectId: string; id: string; key: string };
type List = {
  // open makes three rows and opens their page.
  open: (c: Ctx) => Promise<unknown>;
  button: RegExp;
  // end is where the focus goes after the last row.
  end: string;
  // press is what the keyboard does on a button, Enter if left out.
  press?: (page: Page) => Promise<void>;
  // The phone list has no such button.
  desktopOnly?: boolean;
};

const backButton = (key: string) => `button[aria-label^="Back to work ${key}"]`;
const nth = (key: string, n: number) => key.replace(/\d+$/, String(n));

// review gives the project three tasks in a status and opens the weekly review.
const review = (status: "review" | "someday") => async ({ page, request, projectId, key }: Ctx) => {
  for (const title of ["two", "three"]) await createTaskAPI(request, projectId, title);
  for (const n of [1, 2, 3]) {
    if (status === "review") await callToolAPI(request, "update_task", { task_key: nth(key, n), status: "in_progress" });
    await callToolAPI(request, "update_task", { task_key: nth(key, n), status });
  }
  await page.goto("/review");
};

// openTask also opens the side sheet, which a phone keeps closed.
async function openTask(page: Page, id: string): Promise<void> {
  await page.goto(`/tasks/${id}`);
  const sheet = page.locator("[data-sheet-toggle]:not(.t-sheet-q)");
  if (page.viewportSize()!.width < 768) await sheet.click();
}

async function openSchedule(page: Page, id: string): Promise<void> {
  await openTask(page, id);
  await page.locator("#gtd-toggle").click();
}

const lists: Record<string, List> = {
  inbox: {
    open: async ({ page, request }) => {
      const left = await (await request.get("/api/v1/inbox")).json();
      for (const it of left.data ?? []) await request.delete(`/api/v1/inbox/${it.id}`);
      for (const content of ["first", "second", "third"]) await request.post("/api/v1/inbox", { data: { content } });
      await page.goto("/inbox");
    },
    button: /^Discard inbox item/,
    end: "#capture",
  },
  tags: {
    open: async ({ page, request, id, key }) => {
      for (const value of ["aa", "b b@v1", "cc"]) await callToolAPI(request, "set_tag", { task_key: key, key: "topic", value });
      await page.goto(`/tasks/${id}`);
    },
    button: /^Remove tag /,
    end: "#task-tag-input",
  },
  dependencies: {
    open: async ({ page, request, projectId, id, key }) => {
      const others = [];
      for (const title of ["one", "two", "six"]) others.push((await createTaskAPI(request, projectId, title)).key);
      await callToolAPI(request, "update_task", { task_key: key, depends_on: others });
      await openSchedule(page, id);
    },
    button: /^Remove dependency /,
    end: "#gtd-dep",
  },
  reminders: {
    open: async ({ page, request, id }) => {
      for (let i = 0; i < 3; i++) await request.post(`/tasks/${id}/gtd/reminders`, { form: { cron: "0 9 * * 1", channel: "email", target: "" } });
      await openSchedule(page, id);
    },
    button: /^Delete reminder/,
    end: "#gtd-cron",
  },
  "scheduled messages": {
    open: async ({ page, request, projectId, id, key }) => {
      const session_id = "5b0c8a52-0000-4000-8000-000000000001";
      await sendHookAPI(request, { session_id, hook_event_name: "SessionStart", cwd: "/work/acme" });
      await request.post(`/projects/${projectId}/agent-routes`, { form: { kind: "cwd_prefix", pattern: "/work/acme" } });
      const at = new Date(Date.now() + 86_400_000).toISOString();
      for (let i = 0; i < 3; i++) await callToolAPI(request, "schedule_session_message", { task_key: key, session_id, at, text: "run the import" });
      await openTask(page, id);
    },
    button: /^Cancel the message to /,
    // The line that opens the form, or the heading when no session is live.
    end: ":is(#sched-add, #sched-h):focus",
  },
  "answers to accept": {
    open: async ({ page, request, id, key }) => {
      for (const text of ["Which one?", "How many?", "What next?"]) await askQuestionAPI(request, key, text);
      await openTask(page, id);
    },
    button: /^Accept the recommendation for /,
    end: "#decisions-h",
  },
  links: {
    open: async ({ page, request, id, key }) => {
      for (const n of [1, 2, 3]) await callToolAPI(request, "add_link", { task_key: key, kind: "other", url: `https://example.org/${n}`, title: `doc ${n}` });
      await page.goto(`/tasks/${id}`);
    },
    button: /^Remove link /,
    end: "#links-h",
  },
  "done checkboxes": {
    open: async ({ page, request, projectId }) => {
      for (const title of ["two", "three"]) await createTaskAPI(request, projectId, title);
      await page.goto(`/next?project=${projectId}`);
    },
    button: /^Complete /,
    end: "#view-h",
    desktopOnly: true,
  },
  "review, back to work": { open: review("review"), button: /^Back to work /, end: "#projects-h" },
  "review, do it": { open: review("someday"), button: /^Do it /, end: "#projects-h" },
  "review, drop": {
    open: review("someday"),
    button: /^Drop [A-Z]/,
    end: "#projects-h",
    press: async (page) => {
      await page.keyboard.press("Enter");
      await expect(page.locator(".t-row-decide:not([hidden]) input")).toBeFocused();
      await page.keyboard.type("not worth it");
      await page.keyboard.press("Enter");
    },
  },
};

test.describe("The keyboard goes on to the next row", () => {
  let c: Omit<Ctx, "page" | "request">;

  test.beforeEach(async ({ page, request }) => {
    page.on("dialog", (dialog) => dialog.accept());
    await cleanupTestProjects(request);
    const projectId = await createProjectAPI(request, uniqueName("Rows"));
    c = { projectId, ...(await createTaskAPI(request, projectId, "The task")) };
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, c.projectId);
  });

  const settle = (page: Page) => page.waitForTimeout(700); // the lists that are read again after the answer

  for (const [name, list] of Object.entries(lists)) {
    for (const width of list.desktopOnly ? [1366] : [1366, 390]) {
      test(`${name}, ${width} px`, async ({ page, request }) => {
        await page.setViewportSize({ width, height: 844 });
        await list.open({ page, request, ...c });
        const buttons = page.getByRole("button", { name: list.button });
        await expect(buttons).toHaveCount(3);
        const ids = await buttons.evaluateAll((all) => all.map((b) => b.id));
        expect(new Set(ids).size, "every button has an id of its own").toBe(3);
        const at = (id: string) => page.locator(`[id="${id}"]`);
        const press = list.press ?? ((p: Page) => p.keyboard.press("Enter"));

        // From the middle: the next one, then the one before, then the end.
        await at(ids[1]).focus();
        for (const [left, place] of [[2, at(ids[2])], [1, at(ids[0])], [0, page.locator(list.end).first()]] as [number, Locator][]) {
          await press(page);
          await expect(buttons).toHaveCount(left);
          await settle(page);
          await expect(place).toBeFocused();
          await expect(place).toBeInViewport();
        }
      });
    }

    test(`${name}: the mouse moves the focus to no other button`, async ({ page, request }) => {
      await list.open({ page, request, ...c });
      const buttons = page.getByRole("button", { name: list.button });
      await expect(buttons).toHaveCount(3);
      const others = await buttons.evaluateAll((all) => all.slice(1).map((b) => b.id));
      // The keyboard was on it before: that does not make the press one of the keyboard.
      await buttons.first().focus();
      await buttons.first().click();
      if (list.press) {
        await page.keyboard.type("not worth it");
        await page.getByRole("button", { name: "Drop", exact: true }).click();
      }
      await expect(buttons).toHaveCount(2);
      await settle(page);
      expect(others).not.toContain(await page.evaluate(() => document.activeElement!.id));
    });
  }

  // An open task page and weekly review, the button of the first row focused, and
  // what somebody else does to take that row away.
  for (const [name, take] of [
    ["links", (request, key) => callToolAPI(request, "remove_link", { task_key: key, url: "https://example.org/1" })],
    ["review, back to work", (request, key) => callToolAPI(request, "update_task", { task_key: nth(key, 1), status: "in_progress" })],
  ] as [string, (request: APIRequestContext, key: string) => Promise<unknown>][]) {
    test(`${name}: a row that somebody else takes away moves the focus to no other button`, async ({ page, request }) => {
      await lists[name].open({ page, request, ...c });
      await page.waitForTimeout(1000); // the live stream is open
      const buttons = page.getByRole("button", { name: lists[name].button });
      const first = page.getByRole("button", { name: name === "links" ? "Remove link doc 1" : `Back to work ${nth(c.key, 1)}` });
      await first.focus();
      await take(request, c.key);
      await expect(first).toHaveCount(0);
      await expect(buttons).toHaveCount(2);
      await settle(page);
      await expect(page.locator("body")).toBeFocused();
    });
  }

  test("a row removed here, then the next one by somebody else: the focus does not go on", async ({ page, request }) => {
    await lists.links.open({ page, request, ...c });
    await page.waitForTimeout(1000);
    await page.getByRole("button", { name: "Remove link doc 1" }).focus();
    await page.keyboard.press("Enter");
    const next = page.getByRole("button", { name: "Remove link doc 2" });
    await expect(next).toBeFocused();
    await callToolAPI(request, "remove_link", { task_key: c.key, url: "https://example.org/2" });
    await expect(next).toHaveCount(0);
    await settle(page);
    await expect(page.locator("body")).toBeFocused();
  });

  // All blocks of the weekly review come with one request: one right after the
  // press, one with the push about the same change.
  test("a decision on /review reads the page at most twice", async ({ page, request }) => {
    await lists["review, back to work"].open({ page, request, ...c });
    await page.waitForTimeout(1000);
    let reads = 0;
    page.on("request", (r) => void (r.method() === "GET" && new URL(r.url()).pathname === "/review" && reads++));
    await page.getByRole("button", { name: `Back to work ${nth(c.key, 1)}` }).click();
    await settle(page);
    await page.waitForTimeout(1000);
    expect(reads).toBeGreaterThan(0);
    expect(reads).toBeLessThanOrEqual(2);
    await expect(page.locator("section:has(> .t-h #check-h) > .t-h")).toContainText("2");
  });

  // A push asks for the list, the row goes, and only then the old list arrives with
  // the row still in it. The next push takes the row away again.
  for (const [name, press, after] of [
    ["a middle row", 2, (key) => backButton(nth(key, 3))],
    ["the last row", 1, () => "#projects-h"],
  ] as [string, number, (key: string) => string][]) {
    test(`an old list that comes after the answer does not take the focus: ${name}`, async ({ page, request }) => {
      await lists["review, back to work"].open({ page, request, ...c });
      await page.waitForTimeout(1000); // the live stream is open
      if (name === "the last row") {
        for (const n of [2, 3]) await callToolAPI(request, "update_task", { task_key: nth(c.key, n), status: "in_progress" });
      }
      const buttons = page.getByRole("button", { name: lists["review, back to work"].button });
      const rows = name === "the last row" ? 1 : 3;
      await expect(buttons).toHaveCount(rows);
      await settle(page);

      let release = () => {};
      const released = new Promise<void>((done) => (release = done));
      let reads = 0;
      await page.route("**/review", async (route) => {
        const response = await route.fetch();
        if (++reads === 1) await released;
        await route.fulfill({ response });
      });
      const button = page.locator(backButton(nth(c.key, press)));
      await button.focus();
      const old = page.waitForRequest("**/review");
      await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("gtd-changed", { bubbles: true })));
      await old;
      await expect.poll(() => reads).toBe(1);
      await page.keyboard.press("Enter");
      await expect(button).toHaveCount(0);
      await settle(page); // the push about the change waits behind the old list, not after it
      release();
      await expect(button).toHaveCount(1); // the old list
      await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("gtd-changed", { bubbles: true })));
      await expect(buttons).toHaveCount(rows - 1);
      await settle(page);
      await expect(page.locator(after(c.key))).toBeFocused();
    });
  }

  test("a reason being typed on /review stays, and the other blocks follow after it", async ({ page, request }) => {
    await lists["review, drop"].open({ page, request, ...c });
    const other = await createTaskAPI(request, c.projectId, "handed over");
    await page.waitForTimeout(1000);
    await page.getByRole("button", { name: `Drop ${nth(c.key, 1)}` }).click();
    const reason = page.getByRole("textbox", { name: `Why drop ${nth(c.key, 1)}` });
    await reason.pressSequentially("half a sentence");
    for (const status of ["in_progress", "review"]) await callToolAPI(request, "update_task", { task_key: other.key, status });
    await settle(page);
    await expect(reason).toBeFocused();
    await expect(reason).toHaveValue("half a sentence");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(page.getByRole("button", { name: `Back to work ${other.key}` })).toBeVisible();
  });
});
