// covers: internal/gtd/web internal/task/views/task_sheet* static/js/task-sheet.js internal/apps/assets/css
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import {
  createProjectAPI,
  createTaskAPI,
  deleteProjectAPI,
  deleteTaskAPI,
  expectPushKeepsCursor,
  getTaskAPI,
  uniqueName,
  updateTaskAPI,
} from "./helpers";

test.describe("The detail column of a list", () => {
  let projectId: string;
  let ids: string[]; // in the order of the list
  let keys: Record<string, string>;

  test.use({ viewport: { width: 1440, height: 900 } });

  test.beforeEach(async ({ page, request }) => {
    projectId = await createProjectAPI(request, uniqueName("Peek"));
    keys = {};
    for (const title of ["PeekOne", "PeekTwo", "PeekThree"]) {
      const { id, key } = await createTaskAPI(request, projectId, title);
      keys[id] = key;
    }
    await page.goto(`/all?project=${projectId}`);
    await expect(page.locator('tr[id^="row-"]')).toHaveCount(3);
    ids = await page.locator('tr[id^="row-"]').evaluateAll((rows) => rows.map((r) => r.id.slice(4)));
  });
  test.afterEach(async ({ request }) => deleteProjectAPI(request, projectId));

  // The panel names its task by its key.
  const shown = (page: Page, id: string) => expect(page.locator("#t-detail > section")).toHaveAttribute("aria-label", `Task ${keys[id]}`);
  const current = async (page: Page) => (await page.locator("tr.t-cur").getAttribute("id"))!.slice(4);
  const open = async (page: Page, id: string) => {
    await page.locator(`#row-${id}`).getByText("todo", { exact: true }).click();
    await shown(page, id);
    await expect(page.locator("#t-detail #gtd-schedule[hx-get]")).toBeVisible();
  };
  const flagged = async (page: Page, id: string) => Boolean((await getTaskAPI(page.request, id)).flagged);

  test("shows what an agent changes", async ({ page, request }) => {
    await open(page, ids[0]!);
    await expect(page.locator("#t-detail #task-priority")).toContainText("medium", { ignoreCase: true });
    await updateTaskAPI(request, ids[0]!, { priority: "critical", title: "PeekRenamed" });
    await expect(page.locator("#t-detail #task-priority")).toContainText("critical", { ignoreCase: true, timeout: 2000 });
    await expect(page.locator("#t-detail #task-title")).toContainText("PeekRenamed");
  });

  test("an open editor keeps its text and the focus", async ({ page, request }) => {
    await open(page, ids[0]!);
    await page.locator("#t-detail #task-title-btn").click();
    const title = page.locator("#t-detail #task-title input[name=title]");
    await title.fill("half a title");
    await updateTaskAPI(request, ids[0]!, { priority: "critical" });
    await page.waitForTimeout(2000);
    await expect(title).toHaveValue("half a title");
    await expect(title).toBeFocused();
    await title.press("Escape");
    await expect(page.locator("#t-detail #task-priority")).toContainText("critical", { ignoreCase: true });
  });

  test("every push of the page leaves the title editor alone", async ({ page }) => {
    await expectPushKeepsCursor(page, `/all?project=${projectId}`, ["#t-detail #task-title input[name=title]"], {
      open: async (p) => {
        await open(p, ids[0]!);
        await p.locator("#t-detail #task-title-btn").click();
      },
    });
  });

  test("follows j and k, and f and x act on the task it shows", async ({ page }) => {
    await open(page, ids[0]!);
    await page.keyboard.press("j");
    await page.keyboard.press("f");
    await shown(page, ids[1]!);
    await expect.poll(() => flagged(page, ids[1]!)).toBe(true);
    expect(await flagged(page, ids[0]!)).toBe(false);
    await expect(page.locator("#t-detail #gtd-panel")).toContainText("flagged");

    // The list puts flagged tasks first, so the next row is read from the page.
    await expect(page.locator('tr[id^="row-"]').first()).toHaveId(`row-${ids[1]}`);
    await page.keyboard.press("j");
    const next = await current(page);
    expect(next).not.toBe(ids[1]);
    await shown(page, next);
    await page.keyboard.press("x");
    await expect.poll(async () => (await getTaskAPI(page.request, next)).status).toBe("done");
  });

  const status = async (page: Page, id: string) => (await getTaskAPI(page.request, id)).status;
  const isCurrent = async (page: Page, id: string) => {
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${id}`);
    await shown(page, id);
  };

  test("after x the next row is current and in the column, so x and f go on", async ({ page }) => {
    await open(page, ids[1]!);
    await page.keyboard.press("x");
    await expect(page.locator(`#row-${ids[1]}`)).toHaveCount(0);
    await isCurrent(page, ids[2]!);
    await page.keyboard.press("f");
    await expect.poll(() => flagged(page, ids[2]!)).toBe(true);
    // Flagged tasks come first: the row moved up and the other one is the last.
    await expect(page.locator('tr[id^="row-"]').first()).toHaveId(`row-${ids[2]}`);
    await isCurrent(page, ids[2]!);
    await page.keyboard.press("j");
    await isCurrent(page, ids[0]!);
    await page.keyboard.press("x");
    await isCurrent(page, ids[2]!); // at the end it is the row before
    await page.keyboard.press("x");
    await expect(page.locator('tr[id^="row-"]')).toHaveCount(0);
    await expect(page.locator("#t-detail")).toContainText(`${keys[ids[2]!]} was the last one in this list`);
    const hint = page.locator("#t-detail [data-peek-hint]");
    expect(await hint.evaluate((el) => el.getBoundingClientRect().right <= el.closest("section")!.getBoundingClientRect().right), "not cut off").toBe(true);
    expect(await Promise.all(ids.map((id) => status(page, id)))).toEqual(["done", "done", "done"]);
  });

  test("x without the column, and the box under the mouse, move the current row too", async ({ page }) => {
    await page.keyboard.press("j");
    await page.keyboard.press("x");
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${ids[1]}`);
    await expect(page.locator("#t-detail [data-peek-close]"), "it was not open").toHaveCount(0);
    await open(page, ids[1]!);
    await page.locator(`#row-${ids[1]} [data-row-action=check]`).click();
    await isCurrent(page, ids[2]!);
  });

  test("a held x completes one task", async ({ page }) => {
    await open(page, ids[0]!);
    await page.keyboard.down("x");
    await isCurrent(page, ids[1]!);
    for (let i = 0; i < 4; i++) await page.keyboard.down("x");
    await page.keyboard.up("x");
    await page.waitForTimeout(500);
    expect(await status(page, ids[1]!)).toBe("todo");
    await isCurrent(page, ids[1]!);
  });

  test("a task that an agent completes stays in the column, and j goes on from its place", async ({ page, request }) => {
    await open(page, ids[1]!);
    for (const next of ["in_progress", "review", "done"]) await updateTaskAPI(request, ids[1]!, { status: next });
    await expect(page.locator(`#row-${ids[1]}`)).toHaveCount(0);
    await expect(page.locator("#t-detail #task-status")).toContainText("done");
    await shown(page, ids[1]!);
    await page.keyboard.press("x");
    await page.keyboard.press("j");
    await isCurrent(page, ids[2]!);
    expect(await status(page, ids[2]!)).toBe("todo");
  });

  const agentCompletes = async (page: Page, id: string) => {
    for (const next of ["in_progress", "review", "done"]) await updateTaskAPI(page.request, id, { status: next });
    await expect(page.locator(`#row-${id}`)).toHaveCount(0);
    await page.waitForTimeout(300);
  };

  test("an own flag or a failed x does not make an agent's change the person's", async ({ page }) => {
    await open(page, ids[1]!);
    await page.keyboard.press("f");
    await expect(page.locator('tr[id^="row-"]').first()).toHaveId(`row-${ids[1]}`); // the list was read again
    await agentCompletes(page, ids[1]!);
    await shown(page, ids[1]!);
    await expect(page.locator("tr.t-cur")).toHaveCount(0);

    await open(page, ids[0]!);
    await page.route("**/checkoff?*", (route) => route.fulfill({ status: 500, body: "" }));
    const failed = page.waitForResponse(/checkoff/);
    await page.keyboard.press("x");
    await failed;
    await agentCompletes(page, ids[0]!);
    await shown(page, ids[0]!);
    await expect(page.locator("tr.t-cur")).toHaveCount(0);
  });

  test("a second x before the list comes does not reopen the task", async ({ page }) => {
    await open(page, ids[0]!);
    await page.route(/\/all\?/, async (route) => {
      await new Promise((r) => setTimeout(r, 700));
      await route.continue();
    });
    await page.keyboard.press("x");
    await expect(page.locator(`#row-${ids[0]}`)).toHaveClass(/t-row-done/);
    await page.keyboard.press("x");
    await isCurrent(page, ids[1]!);
    expect(await status(page, ids[0]!)).toBe("done");
    expect(await status(page, ids[1]!)).toBe("todo");
  });

  test("saving text later does not move the column", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    const due = page.locator("#t-detail #gtd-panel input[name=dueAt]");
    await due.fill("2030-01-02");
    await page.locator(`#row-${ids[0]} [data-row-action=check]`).click();
    await expect(page.locator(`#row-${ids[0]}`)).toHaveCount(0);
    await expect(due).toHaveValue("2030-01-02");
    await due.press("Enter");
    await expect.poll(async () => (await getTaskAPI(page.request, ids[0]!)).dueAt ?? "").toContain("2030-01-02");
    await page.waitForTimeout(500);
    await shown(page, ids[0]!);
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.keyboard.press("j");
    await isCurrent(page, ids[1]!);
  });

  test("x on a task with open subtasks asks in its row", async ({ page, request }) => {
    await createTaskAPI(request, projectId, "PeekStep", { parentTaskID: ids[2]! });
    await expect(page.locator('tr[id^="row-"]')).toHaveCount(4);
    await open(page, ids[2]!);
    await page.keyboard.press("x");
    const anyway = page.locator(`#row-${ids[2]}`).getByRole("button", { name: "Close anyway" });
    await expect(anyway).toBeVisible();
    await page.waitForTimeout(700);
    await anyway.click();
    await expect.poll(() => status(page, ids[2]!)).toBe("done");
  });

  // The title column is narrow beside the open detail column: the question has a
  // line of its own, as wide as the row, and no key breaks at its hyphen.
  test("the question of x can be read whole in its row", async ({ page, request }) => {
    await createTaskAPI(request, projectId, "PeekStep", { parentTaskID: ids[1]! });
    for (let i = 0; i < 7; i++) await createTaskAPI(request, projectId, `PeekStep${i}`, { parentTaskID: ids[2]! });
    for (const [width, dark] of [[1280, false], [1280, true], [390, false], [390, true]] as const) {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: dark ? "dark" : "light" });
      await page.goto(`/all?project=${projectId}`);
      for (const [id, most] of [[ids[1]!, 50], [ids[2]!, 150]] as const) {
        const at = `${width} ${dark ? "dark" : "light"} ${keys[id]}`;
        const row = page.locator(`#row-${id}`);
        const titleTop = () => row.evaluate((r) => r.querySelector(".t-row-title")!.getClientRects()[0]!.top - r.getBoundingClientRect().top);
        const before = { height: (await row.boundingBox())!.height, title: await titleTop() };
        await row.locator("[data-row-action=check]").evaluate((b: HTMLElement) => b.click()); // the box is hidden on a phone
        const ask = row.locator(".t-confirm-close");
        await expect(ask).toContainText("still open");
        const seen = await ask.evaluate((q) => {
          window.scrollBy(0, q.getBoundingClientRect().top - 400); // scrollIntoView would also scroll a cell that cuts the text off
          const row = q.closest("tr")!.getBoundingClientRect();
          const cut: string[] = [], broken: string[] = [];
          const texts = document.createTreeWalker(q, NodeFilter.SHOW_TEXT);
          while (texts.nextNode()) {
            const text = texts.currentNode as Text;
            for (const word of text.data.matchAll(/\S+/g)) {
              const range = document.createRange();
              range.setStart(text, word.index);
              range.setEnd(text, word.index + word[0].length);
              const lines = [...range.getClientRects()];
              if (lines.length !== 1) broken.push(word[0]);
              // Where a word is cut off, the page has something else at its end.
              if (lines.some((b) => b.right > row.right || !q.contains(document.elementFromPoint(b.right - 1, b.top + b.height / 2)))) cut.push(word[0]);
            }
          }
          return { cut, broken };
        });
        expect(seen, at).toEqual({ cut: [], broken: [] });
        expect((await row.boundingBox())!.height - before.height, at).toBeLessThanOrEqual(most);
        expect(Math.abs((await titleTop()) - before.title), at).toBeLessThanOrEqual(1.5);
      }
    }
  });

  // Beside the sidebar on a tablet the fixed columns left the title 25-100 px.
  for (const width of [768, 900, 1000, 1024, 1279, 1280, 1320, 1400]) test(`a long title can be read in a window of ${width} px`, async ({ page, request }) => {
    const title = "Paint the garden fence green before the first frost and write down which paint was used";
    for (const id of ids) await updateTaskAPI(request, id, { title, type: "bug", dueAt: "2030-01-02" });
    for (const next of ["in_progress", "review"]) await updateTaskAPI(request, ids[0]!, { status: next });
    await updateTaskAPI(request, ids[1]!, { status: "someday" });
    for (const id of [ids[0]!, ids[1]!]) await createTaskAPI(request, projectId, "PeekStep", { parentTaskID: id });
    for (const dark of [false, true]) {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: dark ? "dark" : "light" });
      for (const [url, rows] of [[`/all?project=${projectId}`, [ids[2]!]], ["/review", [ids[0]!, ids[1]!]]] as const) {
        await page.goto(url);
        for (const id of rows) {
          const at = `${width} ${dark ? "dark" : "light"} ${url} ${keys[id]}`;
          const row = page.locator(`#row-${id}`);
          const seen = () => row.evaluate((r) => {
            const lines = new Set([...r.querySelector(".t-row-title")!.getClientRects()].map((b) => Math.round(b.top))).size;
            // Every text and button of the row, and those that share a place.
            const parts = [...r.querySelectorAll(".c-key a, .t-row-title, .c-st, .c-due, .c-flag button, .c-chk button, .t-confirm-close button")];
            const boxes = parts.flatMap((p) => {
              const range = document.createRange();
              range.selectNodeContents(p);
              return [...range.getClientRects()].filter((b) => b.width > 0 && b.height > 0).map((b) => ({ p, b }));
            });
            const over = boxes.flatMap((x, i) => boxes.slice(i + 1)
              .filter((y) => x.p !== y.p && x.b.left < y.b.right - 1 && y.b.left < x.b.right - 1 && x.b.top < y.b.bottom - 3 && y.b.top < x.b.bottom - 3)
              .map((y) => `${x.p.textContent} / ${y.p.textContent}`));
            return { lines, over, wide: document.documentElement.scrollWidth - document.documentElement.clientWidth };
          });
          await expect(row).toBeVisible();
          const plain = await seen();
          expect(plain.lines, at).toBeLessThanOrEqual(3);
          expect({ ...plain, lines: 0 }, at).toEqual({ lines: 0, over: [], wide: 0 });
          await expect(row.locator("[data-row-action=check]"), `${at}: only a phone has no box`).toBeVisible();
          if (url !== "/review") continue;
          const title = await row.locator(".t-row-title").boundingBox();
          await row.locator("[data-row-action=check]").click();
          await expect(row.getByRole("button", { name: "Close anyway" })).toBeVisible();
          expect({ ...(await seen()), lines: 0 }, `${at} asked`).toEqual({ lines: 0, over: [], wide: 0 });
          expect(Math.abs((await row.locator(".t-row-title").boundingBox())!.height - title!.height), `${at}: the title does not move apart`).toBeLessThanOrEqual(1);
        }
      }
    }
  });

  test("a task that asked first and is then closed by an agent stays in the column", async ({ page, request }) => {
    const step = await createTaskAPI(request, projectId, "PeekStep", { parentTaskID: ids[1]! });
    await expect(page.locator('tr[id^="row-"]')).toHaveCount(4);
    await open(page, ids[1]!);
    await page.keyboard.press("x");
    await expect(page.locator(`#row-${ids[1]}`).getByRole("button", { name: "Close anyway" })).toBeVisible();
    await agentCompletes(page, step.id); // the last open step closes its parent
    await expect(page.locator(`#row-${ids[1]}`)).toHaveCount(0);
    await page.waitForTimeout(300);
    await shown(page, ids[1]!);
    await expect(page.locator("tr.t-cur")).toHaveCount(0);
  });

  // The row that comes back with the question, or after a flag, is a row of the
  // review: it has the buttons of its block, and in To check the age.
  test("a row of /review keeps its buttons and age when x asks and after f", async ({ page, request }) => {
    const [check, someday] = [ids[0]!, ids[1]!];
    for (const id of [check, someday]) await createTaskAPI(request, projectId, "PeekStep", { parentTaskID: id });
    for (const next of ["in_progress", "review"]) await updateTaskAPI(request, check, { status: next });
    await updateTaskAPI(request, someday, { status: "someday" });
    // The blocks read themselves again after a flag: without that the row the
    // server sent back is what stays on the page.
    let reload = true;
    await page.route("**/review", (route) => (reload || !route.request().headers()["hx-request"] ? route.continue() : route.abort()));
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 900 });
      reload = true;
      await page.goto("/review");
      reload = false;
      for (const [id, buttons, age] of [[check, ["Back to work"], "0d"], [someday, ["Do it", "Drop"], ""]] as const) {
        const row = page.locator(`#row-${id}`);
        const whole = async (when: string) => {
          for (const name of buttons) await expect(row.getByRole("button", { name: `${name} ${keys[id]}` }), `${width} ${when}`).toBeVisible();
          await expect(row.locator(".c-due"), `${width} ${when}`).toHaveText(age);
        };
        await whole("loaded");
        for (const when of ["flag", "flag taken off"]) {
          const answer = page.waitForResponse((r) => r.url().includes(`/tasks/${id}/flag`));
          await row.locator("[data-row-action=flag]").evaluate((b: HTMLElement) => b.click());
          await answer;
          await expect(row.locator("[data-row-action=flag]")).toHaveAttribute("aria-pressed", String(when === "flag"));
          await whole(when);
        }
        if (id === someday) await row.getByRole("button", { name: "Drop" }).click();
        await row.locator("[data-row-action=check]").evaluate((b: HTMLElement) => b.click()); // the box is hidden on a phone
        await expect(row.getByRole("button", { name: "Close anyway" })).toBeVisible();
        await whole("asked");
        const text = (await row.locator(".t-confirm-close > span").boundingBox())!;
        expect(text.height, `${width}: the question is not squeezed beside the icons`).toBeLessThanOrEqual(65);
        if (id !== someday) continue;
        // The reason field that was open stays open, and its button says so.
        await expect(page.locator(`#drop-${id} input[name=reason]`)).toBeVisible();
        await expect(row.getByRole("button", { name: "Drop" })).toHaveAttribute("aria-expanded", "true");
      }
    }
    await page.unroute("**/review");
    await page.locator(`#row-${check}`).getByRole("button", { name: "Back to work" }).click();
    await expect.poll(() => status(page, check)).toBe("in_progress");
  });

  test("x at the end of a table of /review stays in that table", async ({ page, request }) => {
    for (const id of [ids[0]!, ids[1]!]) for (const next of ["in_progress", "review"]) await updateTaskAPI(request, id, { status: next });
    await updateTaskAPI(request, ids[2]!, { status: "someday" });
    await page.goto("/review");
    const check = page.getByRole("table", { name: "To check" }).locator('tr[id^="row-"]');
    await expect(page.locator(`#row-${ids[2]}`)).toBeVisible();
    const last = await check.last().getAttribute("id");
    const before = await check.nth((await check.count()) - 2).getAttribute("id");
    for (let i = 0; i < 100 && !(await page.locator(`#${last}.t-cur`).count()); i++) await page.keyboard.press("j");
    await page.keyboard.press("x");
    await expect(page.locator(`#${last}`)).toHaveCount(0);
    await expect(page.locator("tr.t-cur")).toHaveId(before!);
  });

  test("x keeps text that is not saved and gives it the focus", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    const due = page.locator("#t-detail #gtd-panel input[name=dueAt]");
    await due.fill("2030-01-02");
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.keyboard.press("x");
    await expect(due).toBeFocused();
    await expect(due).toHaveValue("2030-01-02");
    expect(await status(page, ids[0]!)).toBe("todo");
  });

  test("keys in a help sheet do not reach the list behind it", async ({ page }) => {
    await open(page, ids[0]!);
    const help = page.locator('#t-detail [data-dialog-open="help-sched"]');
    await help.click();
    for (const key of ["j", "f", "x", "Escape"]) await page.keyboard.press(key);
    await expect(page.locator("#help-sched")).toBeHidden();
    await expect(help).toBeFocused();
    await page.waitForTimeout(500);
    await shown(page, ids[0]!);
    expect(await status(page, ids[0]!)).toBe("todo");
    expect(await flagged(page, ids[0]!)).toBe(false);
    await page.keyboard.press("Escape");
    await expect(page.locator("#t-detail [data-peek-close]")).toHaveCount(0);
  });

  test("Escape right after j closes it for good", async ({ page }) => {
    await open(page, ids[0]!);
    await page.keyboard.press("j");
    await page.keyboard.press("Escape");
    await page.waitForTimeout(1000);
    await expect(page.locator("#t-detail [data-peek-close]")).toHaveCount(0);
    await page.keyboard.press("k");
    await page.waitForTimeout(500);
    await expect(page.locator("#t-detail [data-peek-close]"), "a closed column stays closed").toHaveCount(0);
  });

  test("text that is not saved keeps the row and gets the focus", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    const due = page.locator("#t-detail #gtd-panel input[name=dueAt]");
    await due.fill("2030-01-02");
    await page.locator("#t-detail > section > .t-h h2").click();
    await expect(due).not.toBeFocused();
    await page.keyboard.press("j");
    await expect(due).toBeFocused();
    await expect(due).toHaveValue("2030-01-02");
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${ids[0]}`);
    await shown(page, ids[0]!);
  });

  test("a title saved by leaving its field does not stop j", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator("#t-detail #task-title-btn").click();
    await page.locator("#t-detail #task-title input[name=title]").fill("PeekSaved");
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.keyboard.press("j");
    await shown(page, ids[1]!);
    await expect.poll(async () => (await getTaskAPI(page.request, ids[0]!)).title).toBe("PeekSaved");
  });

  test("a held j loads the column once", async ({ page }) => {
    await open(page, ids[0]!);
    const asked: string[] = [];
    page.on("request", (r) => void (/\/peek$/.test(r.url()) && asked.push(r.url())));
    // Sent inside the page: on a busy machine presses from here come slower than a held
    // key repeats. The pause is that of a real repeat, so a column that does not wait
    // for the key to rest asks each time.
    await page.evaluate(async () => {
      for (let i = 0; i < 7; i++) {
        document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true, repeat: i > 0 }));
        await new Promise((r) => setTimeout(r, 40));
      }
    });
    await shown(page, ids[2]!);
    expect(asked.length).toBeLessThanOrEqual(2);
  });

  test("after Back the column and the keys agree, whatever was marked meanwhile", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#gtd-sidebar a[href="/next"]').first().click();
    await expect(page).toHaveURL(/\/next$/);
    await page.locator('tr[id^="row-"]').first().waitFor();
    await page.keyboard.press("j");
    await page.keyboard.press("j");
    await page.goBack();
    await expect(page).toHaveURL(/project=/);
    await shown(page, ids[0]!);
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${ids[0]}`);
    await page.keyboard.press("f");
    await expect.poll(() => flagged(page, ids[0]!)).toBe(true);

    await page.goForward();
    await expect(page).toHaveURL(/\/next$/);
    await page.locator('tr[id^="row-"]').first().waitFor();
    await page.keyboard.press("j");
    await page.waitForTimeout(500);
    await expect(page.locator("#t-detail [data-peek-close]"), "it was never opened here").toHaveCount(0);
  });

  test("an open schedule editor with nothing changed does not stop j", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    await expect(page.locator("#t-detail #gtd-due")).toBeVisible();
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.keyboard.press("j");
    await shown(page, ids[1]!);
  });

  test("a changed checkbox is text that is not saved too", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    await page.locator("#t-detail input[name=flagged]").check();
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.keyboard.press("j");
    await expect(page.locator("#t-detail input[name=flagged]")).toBeFocused();
    await shown(page, ids[0]!);
  });

  test("a slow or failed load never leaves the task before in the column", async ({ page }) => {
    await open(page, ids[0]!);
    let answer: () => void = () => undefined;
    const wait = new Promise<void>((r) => (answer = r));
    await page.route(`**/tasks/${ids[1]}/peek`, async (route) => {
      await wait;
      await route.fulfill({ status: 500, body: "" });
    });
    await page.keyboard.press("j");
    await expect(page.locator("#t-detail")).toContainText("loading…");
    await expect(page.locator("#t-detail [data-peek-task]")).toHaveCount(0);
    answer();
    await expect(page.locator("#t-detail [data-peek-close]")).toHaveCount(0);
  });

  test("the mark of the row stays after a change, and a deleted task leaves the column", async ({ page, request }) => {
    await open(page, ids[0]!);
    await updateTaskAPI(request, ids[0]!, { title: "PeekRenamed" });
    await expect(page.locator(`#row-${ids[0]}`)).toContainText("PeekRenamed");
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${ids[0]}`);
    await deleteTaskAPI(request, ids[0]!);
    await expect(page.locator("#t-detail [data-peek-close]")).toHaveCount(0);
    await expect(page.locator("#t-detail")).toContainText(`${keys[ids[0]!]} was not found`);
  });

  test("a column that Back brought after a reload closes too", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#gtd-sidebar a[href="/next"]').first().click();
    await expect(page).toHaveURL(/\/next$/);
    await page.reload();
    await page.goBack();
    await expect(page).toHaveURL(/project=/);
    await shown(page, ids[0]!);
    await page.route(`**/tasks/${ids[1]}/peek`, (route) => route.fulfill({ status: 500, body: "" }));
    await page.keyboard.press("j");
    await expect(page.locator("#t-detail [data-peek-close]")).toHaveCount(0);
    await expect(page.locator("#t-detail")).toContainText("click a row");
  });

  test("a window without the column is not held by it", async ({ page }) => {
    await open(page, ids[0]!);
    await page.locator('#t-detail [aria-label="Edit schedule"]').click();
    await page.locator("#t-detail #gtd-due").fill("2030-01-02");
    await page.locator("#t-detail > section > .t-h h2").click();
    await page.setViewportSize({ width: 1024, height: 900 });
    await page.keyboard.press("j");
    await expect(page.locator("tr.t-cur")).toHaveId(`row-${ids[1]}`);
  });
});
