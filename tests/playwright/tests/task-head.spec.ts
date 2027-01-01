// covers: internal/task/views/task_head* internal/task/views/task_inline* internal/task/views/task_badges* internal/task/views/task_tags* internal/task/views/status*
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, cleanupTestProjects, createProjectAPI, createTaskAPI, deleteProjectAPI, getTaskAPI, pushAll, uniqueName } from "./helpers";

// Safari skips buttons on Tab unless the person turned that on in its settings;
// Option+Tab always reaches them.
let TAB = "Tab";
test.beforeEach(({ browserName }) => {
  TAB = browserName === "webkit" ? "Alt+Tab" : "Tab";
});

// tabTo presses Tab until the element has the focus, as a person without a mouse does.
async function tabTo(page: Page, selector: string): Promise<void> {
  for (let i = 0; i < 80; i++) {
    await page.keyboard.press(TAB);
    if (await page.locator(selector).evaluate((el) => el === document.activeElement)) return;
  }
  throw new Error(`Tab never reached ${selector}`);
}

// drawn waits until an editor that has just opened is on the screen. Safari's
// engine follows the autofocus attribute only then, and would take the focus
// back from a field that a script, faster than any person, has moved to.
async function drawn(page: Page): Promise<void> {
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
}

async function openStatus(page: Page): Promise<void> {
  await page.locator("button#task-status").click();
  await expect(page.locator("#task-status select")).toBeFocused();
  await drawn(page);
}

// hitSize is how far from its centre a press still lands on the element.
async function hitSize(page: Page, selector: string): Promise<{ width: number; height: number }> {
  await page.locator(selector).first().scrollIntoViewIfNeeded();
  return page.locator(selector).first().evaluate((el) => {
    const r = el.getBoundingClientRect();
    const [x, y] = [r.left + r.width / 2, r.top + r.height / 2];
    const reach = (dx: number, dy: number) => {
      let n = 0;
      while (n < 60 && el.contains(document.elementFromPoint(x + dx * (n + 1), y + dy * (n + 1)))) n++;
      return n;
    };
    return { width: reach(-1, 0) + reach(1, 0) + 1, height: reach(0, -1) + reach(0, 1) + 1 };
  });
}

test.describe("Task head: values edited in place", () => {
  let projectId = "";
  let id = "";
  let key = "";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
  });
  test.beforeEach(async ({ page, request }) => {
    projectId = await createProjectAPI(request, uniqueName("Hed"));
    ({ id, key } = await createTaskAPI(request, projectId, "HeadTask"));
    await page.goto(`/tasks/${id}`);
    await page.waitForTimeout(1000); // the parts that load after the page
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  for (const [field, value, shown] of [["type", "bug", "bug"], ["priority", "high", "HIGH"], ["status", "in_progress", "in progress"]]) {
    test(`${field} is changed by keyboard and keeps the focus`, async ({ page, request }) => {
      await tabTo(page, `#task-${field}`);
      await page.keyboard.press("Enter");
      const select = page.getByRole("combobox", { name: field });
      await expect(select).toBeFocused();
      await select.selectOption(value);
      await expect(page.locator(`button#task-${field}`)).toContainText(shown);
      await expect(page.locator(`#task-${field}`)).toBeFocused();
      expect((await getTaskAPI(request, id))[field]).toBe(value);
      // The refresh that follows the save keeps the focus too, and is not held by it.
      await callToolAPI(request, "update_task", { task_key: key, title: "Renamed" });
      await expect(page.locator("h1")).toHaveText("Renamed");
      await expect(page.locator(`#task-${field}`)).toBeFocused();
    });

    test(`${field}: Escape and Cancel give the focus back`, async ({ page }) => {
      for (const leave of ["Escape", "Cancel"]) {
        await page.locator(`#task-${field}`).focus();
        await page.keyboard.press("Enter");
        await expect(page.locator(`#task-${field} select`)).toBeFocused();
        await drawn(page);
        if (leave === "Escape") await page.keyboard.press("Escape");
        else await page.locator(`#task-${field}`).getByRole("button", { name: "Cancel" }).press("Enter");
        await expect(page.locator(`button#task-${field}`)).toBeFocused();
      }
    });
  }

  test("the title is changed and cancelled by keyboard, and stays a heading", async ({ page }) => {
    await tabTo(page, "#task-title-btn");
    await page.keyboard.press("Enter");
    const field = page.getByRole("textbox", { name: "Title", exact: true });
    await expect(field).toBeFocused();
    await field.fill("Not this");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("heading", { level: 1, name: "HeadTask" })).toBeVisible();
    await expect(page.locator("#task-title-btn")).toBeFocused();

    await page.keyboard.press("Enter");
    await expect(field).toBeFocused();
    await field.fill("Second title");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 1, name: "Second title" })).toBeVisible();
    await expect(page.locator("#task-title-btn")).toBeFocused();
  });

  test("arrow keys on a closed list are saved with Enter, not on each step", async ({ page, request }) => {
    await page.locator("#task-priority").click();
    const select = page.locator("#task-priority select");
    await expect(select).toBeFocused();
    // What Chrome on Windows and Linux does for ArrowDown on a closed list.
    const step = (value: string) =>
      select.evaluate((el: HTMLSelectElement, v) => {
        el.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
        el.value = v;
        el.dispatchEvent(new Event("change", { bubbles: true }));
      }, value);
    await step("high");
    await step("critical");
    await page.waitForTimeout(500);
    expect((await getTaskAPI(request, id)).priority).toBe("medium");
    await select.press("Enter");
    await expect(page.locator("button#task-priority")).toContainText("CRITICAL");
    expect((await getTaskAPI(request, id)).priority).toBe("critical");
  });

  test("a button works from the moment it is on the page", async ({ page }) => {
    await page.locator("#task-priority").click();
    await expect(page.locator("#task-priority select")).toBeFocused();
    // The press comes as soon as the button is there, before any timer.
    await page.evaluate(() => {
      new MutationObserver((_, watch) => {
        const button = document.querySelector<HTMLElement>("button#task-priority");
        if (!button) return;
        watch.disconnect();
        button.click();
      }).observe(document.body, { childList: true, subtree: true });
    });
    await page.keyboard.press("Escape");
    await expect(page.locator("#task-priority select")).toBeFocused();
  });

  test("a choice made with the keys is saved on leaving, and not by Cancel or Escape", async ({ page, request }) => {
    const typed = async () => {
      await page.locator("#task-priority").focus();
      await page.keyboard.press("Enter");
      const select = page.locator("#task-priority select");
      await expect(select).toBeFocused();
      await drawn(page);
      await select.evaluate((el: HTMLSelectElement) => {
        el.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
        el.value = "high";
        el.dispatchEvent(new Event("change", { bubbles: true }));
      });
    };
    await typed();
    await page.keyboard.press("Escape");
    await expect(page.locator("button#task-priority")).toContainText("MEDIUM");
    await typed();
    await page.keyboard.press(TAB); // Cancel
    await page.keyboard.press("Enter");
    await expect(page.locator("button#task-priority")).toContainText("MEDIUM");
    await expect(page.locator("#task-priority")).toBeFocused();
    expect((await getTaskAPI(request, id)).priority).toBe("medium");
    await typed();
    await page.keyboard.press(TAB);
    await page.keyboard.press(TAB);
    await expect(page.locator("button#task-priority")).toContainText("HIGH");
  });

  test("leaving a status that needs a note does not take the focus back", async ({ page, request }) => {
    await page.locator("#task-status").focus();
    await page.keyboard.press("Enter");
    const select = page.locator("#task-status select");
    await expect(select).toBeFocused();
    await drawn(page);
    await select.evaluate((el: HTMLSelectElement) => {
      el.dispatchEvent(new KeyboardEvent("keydown", { key: "c", bubbles: true }));
      el.value = "cancelled";
      el.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const comment = page.locator('textarea[name="body"]');
    await comment.click();
    await page.waitForTimeout(300);
    await page.keyboard.type("my comment");
    await expect(comment).toHaveValue("my comment");
    await expect(page.locator('#task-status input[name="reason"]')).toBeVisible();
    expect((await getTaskAPI(request, id)).status).toBe("todo");
  });

  test("a cancelled task shows its reason and is closed with an explanation", async ({ page, request }) => {
    const status = page.locator("#task-status");
    await openStatus(page);
    await status.locator("select").selectOption("cancelled");
    await status.locator('input[name="reason"]').fill("duplicate of the other one");
    await page.keyboard.press("Enter");
    await expect(page.locator("button#task-status")).toContainText("duplicate of the other one");
    expect((await getTaskAPI(request, id)).cancelReason).toBe("duplicate of the other one");

    await openStatus(page);
    const reason = status.locator('input[name="reason"]');
    await expect(reason).toBeHidden();
    await status.locator("select").selectOption("done");
    await expect(reason).toBeFocused();
    await reason.fill("It was finished in the other task");
    await page.keyboard.press("Enter");
    await expect(page.locator("button#task-status")).toContainText("done");
    await expect(page.locator("button#task-status")).not.toContainText("duplicate");
    const closed = await getTaskAPI(request, id);
    expect(closed.status).toBe("done");
    expect(closed.cancelReason).toBeUndefined();
  });

  test("a status without a note is saved after one with a note was picked", async ({ page, request }) => {
    const status = page.locator("#task-status");
    await openStatus(page);
    await status.locator("select").selectOption("cancelled");
    const reason = status.locator('input[name="reason"]');
    await expect(reason).toBeFocused();
    await reason.fill("typed for the cancel");
    await status.locator("select").selectOption("done");
    await expect(reason).toBeFocused();
    await expect(reason).toHaveValue("");
    await status.locator("select").selectOption("in_progress");
    await expect(page.locator("button#task-status")).toContainText("in progress");
    expect((await getTaskAPI(request, id)).status).toBe("in_progress");
  });

  test("the description gives the focus back, also with Escape on Cancel", async ({ page }) => {
    for (const leave of ["field", "Cancel"]) {
      await page.locator("#task-desc-edit").focus();
      await page.keyboard.press("Enter");
      await expect(page.locator("#task-desc textarea")).toBeFocused();
      await drawn(page);
      if (leave === "Cancel") await page.keyboard.press(TAB);
      await page.keyboard.press("Escape");
      await expect(page.locator("#task-desc textarea")).toHaveCount(0);
      await expect(page.locator("#task-desc-edit")).toBeFocused();
    }
  });

  test("Cancel of the title works by keyboard and by mouse, leaving saves", async ({ page }) => {
    const field = page.locator('#task-title input[name="title"]');
    const cancel = page.locator("#task-title").getByRole("button", { name: "Cancel" });
    for (const press of [() => cancel.press("Enter"), () => cancel.click()]) {
      await page.locator("#task-title-btn").focus();
      await page.keyboard.press("Enter");
      await expect(field).toBeFocused();
      await drawn(page);
      await field.fill("Not this");
      await press();
      await expect(page.locator("h1")).toHaveText("HeadTask");
      await expect(page.locator("#task-title-btn")).toBeFocused();
    }
    await page.keyboard.press("Enter");
    await expect(field).toBeFocused();
    await drawn(page);
    await field.fill("Saved on leaving");
    await page.locator('textarea[name="body"]').click();
    await expect(page.locator("h1")).toHaveText("Saved on leaving");
    await expect(page.locator('textarea[name="body"]')).toBeFocused();
  });

  for (const [what, typed, message] of [
    ["too long", "x".repeat(400), /200 characters or less/],
    ["blank", "   ", /title is required/],
  ] as const) {
    test(`a title the server refuses (${what}) stays in the open editor with the reason`, async ({ page, request }) => {
      await page.locator("#task-title-btn").focus();
      await page.keyboard.press("Enter");
      const field = page.locator('#task-title input[name="title"]');
      await expect(field).toBeFocused();
      await field.evaluate((el) => el.removeAttribute("maxlength"));
      await field.fill(typed);
      const refused = page.waitForResponse((r) => r.request().method() === "PUT" && r.status() === 422);
      await field.press("Enter");
      await refused;
      await expect(page.locator("#task-title .t-form-error")).toContainText(message);
      await expect(field).toBeFocused();
      await expect(field).toHaveValue(typed);
      // Leaving tries again and is refused again: the text is still there.
      const again = page.waitForResponse((r) => r.request().method() === "PUT" && r.status() === 422);
      await page.locator('textarea[name="body"]').click();
      await again;
      await expect(field).toHaveValue(typed);
      expect((await getTaskAPI(request, id)).title).toBe("HeadTask");
      // A good title is saved from the same editor.
      await field.fill("Accepted");
      await field.press("Enter");
      await expect(page.locator("h1")).toHaveText("Accepted");
    });
  }

  // Safari does not focus a pressed button, so there the field would be left, and
  // saved, before Cancel gets its click. Holding the focus in the field prevents it.
  test("the field keeps the focus while Cancel is pressed", async ({ page }) => {
    for (const [open, box, field] of [["#task-title-btn", "#task-title", "input"], ["#task-desc-edit", "#task-desc", "textarea"]]) {
      await page.locator(open).click();
      const input = page.locator(`${box} ${field}:not([type=hidden])`).first();
      await expect(input).toBeFocused();
      await page.locator(box).getByRole("button", { name: "Cancel" }).hover();
      await page.mouse.down();
      await expect(input).toBeFocused();
      await page.mouse.up();
      await expect(input).toHaveCount(0);
    }
  });

  test("Escape on the question about open subtasks keeps the status", async ({ page, request }) => {
    await createTaskAPI(request, projectId, "OpenChild", { parentTaskID: id });
    await page.locator("#task-status").click();
    await page.locator("#task-status select").selectOption("done");
    const note = page.locator('#task-status input[name="reason"]');
    const question = page.locator("#task-status[role=alertdialog]");
    // The note comes first when the project asks for one.
    await expect(note.or(question).filter({ visible: true })).toHaveCount(1);
    if (await note.isVisible()) {
      await note.fill("finished outside of the tracker");
      await note.press("Enter");
    }
    await expect(question).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator("button#task-status")).toContainText("todo");
    await expect(page.locator("#task-status")).toBeFocused();
  });

  test("a refresh that was on its way when the editor opened does not close it", async ({ page, request }) => {
    let late = true;
    await page.route("**/head", async (route) => {
      const answer = await route.fetch();
      if (late) await new Promise((done) => setTimeout(done, 1500));
      await route.fulfill({ response: answer });
    });
    const asked = page.waitForRequest("**/head");
    await callToolAPI(request, "update_task", { task_key: key, priority: "critical" });
    await asked;
    await page.locator("#task-title-btn").click();
    const field = page.locator('#task-title input[name="title"]');
    await field.fill("Half a tit");
    await page.waitForTimeout(2000);
    late = false;
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("Half a tit");
    await pushAll(page);
    await expect(field).toHaveValue("Half a tit");
    // The held refresh comes once the editor closes.
    await field.press("Escape");
    await expect(page.locator("#task-priority")).toContainText("CRITICAL");
  });

  test("the values are large enough to press", async ({ page, request }) => {
    const child = await createTaskAPI(request, projectId, "ChildTask", { parentTaskID: id });
    for (const [width, least] of [[390, 44], [1280, 24]]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/tasks/${child.id}`);
      await page.waitForTimeout(1000);
      for (const selector of ["#task-title-btn", "#task-status", "#task-type", "#task-priority", "#task-assignee", "#task-parent a", '[aria-label="Add tag"]']) {
        const size = await hitSize(page, selector);
        expect(size.height, `${selector} height at ${width}`).toBeGreaterThanOrEqual(least);
        expect(size.width, `${selector} width at ${width}`).toBeGreaterThanOrEqual(least);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
  });
});
