// covers: internal/tasktier/views static/js/yaml-editor.js
import { expect, test } from "./user";
import { cleanupTestProjects, createProjectAPI, deleteProjectAPI, expectPushKeepsCursor, uniqueName } from "./helpers";

const plain = `tiers:
  - name: contract
    describe: Changes the API.
`;

// The reviews a tier asks for are edited as text in the tier editor.
test.describe("Reactions in the tier editor", () => {
  let projectId = "";

  test.beforeAll(async ({ request }) => {
    await cleanupTestProjects(request);
    projectId = await createProjectAPI(request, uniqueName("Rct"));
  });
  test.afterAll(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("an added review is saved, shown and gives a new version", async ({ page }) => {
    await page.goto(`/projects/${projectId}/tiers`);
    const text = page.locator("#tier-text");
    const check = page.locator("#tier-check");
    await text.fill(plain);
    await expect(check).toContainText(/valid · 1 tier · version [0-9a-f]{12}/);
    const before = (await check.innerText()).trim();

    await text.press("ControlOrMeta+End");
    await text.pressSequentially("    reactions:\n      - review: securty");
    await expect(check).toContainText('line 5: review: "securty" is not allowed (one of: check, security, codex)');
    await text.fill(`${plain}    reactions:\n      - review: security\n        holds: merge\n`);
    await expect(check).toContainText("valid · 1 tier · 1 review · version");
    const after = (await check.innerText()).trim();
    expect(after.split("version ")[1]).not.toBe(before.split("version ")[1]);

    const save = page.getByRole("button", { name: "Save", exact: true });
    await save.press("Enter");
    await expect(page.locator("#tier-editor [role=status]").first()).toContainText("Saved.");
    await expect(check).toHaveText(after);
    await expect(save, "the new form keeps the focus on Save").toBeFocused();

    await page.goto(`/projects/${projectId}`);
    await expect(page.getByTestId("tier-reactions")).toContainText("security: merging waits (tier gates are off: the tier holds nothing)");
    await expect(page.locator("#task-tiers")).toContainText(after.split("version ")[1]);
  });

  test("typing survives every push", async ({ page }) => {
    test.setTimeout(60_000);
    await expectPushKeepsCursor(page, `/projects/${projectId}/tiers`, ["#tier-text"], { still: true });
    await expectPushKeepsCursor(page, "/settings/tiers", ["#tier-text"], { still: true });
  });

  test("the help sheet fits a phone", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/settings/tiers");
    await page.locator('[data-dialog-open="help-tiers"]').first().click();
    await expect(page.locator("#help-tiers")).toContainText("- review: security");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
    expect(await page.locator("#help-tiers").evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  });
});
