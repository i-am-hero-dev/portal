// covers: internal/task/views/questions* internal/task/handlers/view/question*
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, deleteProjectAPI, inTheme, uniqueName } from "./helpers";

const asked = "May the agent read the access log of the shop for one day, to see which of the pages are slow?";

test.describe("A question that agents closed", () => {
  let projectId = "";
  let task = { id: "", key: "" };

  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Again"));
    task = await createTaskAPI(request, projectId, "SlowPages");
    await callToolAPI(request, "ask_owner", {
      task_key: task.key,
      questions: [{ text: asked, why: "The slow pages are not known.", recommended: "Yes, for one day.", tried: "The metrics hold no paths.", owner_hands: "Read access to the log.", kind: "access" }],
    });
    const say = async (type: string, body: string) => (await callToolAPI(request, "comment_task", { task_key: task.key, type, body })).comment_id;
    const first = await say("decision", "The log is here already: run 7 attached it.");
    const second = await say("decision", "Agree: run 7 attached the log.");
    await callToolAPI(request, "ask_owner", {
      task_key: task.key,
      questions: [{ id: "Q1", no_longer_needed: true, answer: "Run 7 attached the log.", positions: [{ comment_id: first, model: "Claude Opus" }, { comment_id: second, model: "GPT Codex" }] }],
    });
  });

  test.afterEach(async ({ request }) => deleteProjectAPI(request, projectId));

  test("is asked again by the owner, once", async ({ page }, info) => {
    const block = page.locator("#task-questions");
    const button = block.getByRole("button", { name: "Ask me again: Q1" });
    // A phone shows the right column only after its button is pressed.
    const look = async (step: string) => {
      for (const [width, name] of [[390, "phone"], [1440, "desk"]] as const) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(`/tasks/${task.id}`);
        if (width === 390) await page.locator(".t-sheet-toggle:visible").first().click();
        await expect(block.getByRole("heading", { name: "Decisions" })).toBeVisible();
        for (const theme of ["dark", "light"] as const) {
          await inTheme(page, theme, () => block.screenshot({ path: info.outputPath(`${step}-${name}-${theme}.png`) }));
        }
      }
    };

    await look("closed");
    await button.click();
    await expect(block.getByRole("heading", { name: "Questions" })).toBeVisible();
    await expect(block.locator(".t-q")).toContainText("you asked for Q1 again");
    await expect(block.locator(".t-q")).toContainText(asked);
    await expect(block).toContainText("asked again as Q2");
    await expect(button).toHaveCount(0);
    await look("again");

    await page.goto("/all?questions=open");
    await expect(page.getByText("SlowPages").first()).toBeVisible();
  });
});
