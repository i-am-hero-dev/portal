// covers: internal/runner/views/runners* internal/runner/views/machine.go internal/access/views
import { expect, test } from "./user";
import { pairMachineAPI, revokeMachineAPI, uniqueName, ownAddress } from "./helpers";

// The free plan allows three machines. The approval of one more names the limit
// and the way out, and the same code works after a revoke. The shared test user
// may have another plan, so each test signs in as a new one.
test.use({ storageState: { cookies: [], origins: [] } });

const name = (): string => uniqueName("limit").toLowerCase().replace(/[^a-z0-9-]/g, "-");

for (const at of [
  { page: "/settings/runners", field: "#runner-code", check: true },
  { page: "/settings/access", field: "#access-code-in", check: false },
]) {
  test(`${at.page}: a full plan is named and the code stays usable`, async ({ page }, info) => {
    const request = page.request;
    expect((await request.post("/auth/dev-login", { data: { email: `${name()}@example.com` } })).ok()).toBe(true);
    const machines: string[] = [];
    try {
      for (let i = 0; i < 3; i++) machines.push(await pairMachineAPI(request, name()));
      const { code } = await (await request.post("/api/runner/pair", { headers: ownAddress(), data: { name: name(), host: "studio.local" } })).json();

      await page.goto(at.page);
      await page.locator(at.field).fill(code);
      if (at.check) await page.getByRole("button", { name: "Check", exact: true }).click();
      await page.getByRole("button", { name: "Approve", exact: true }).click();
      const line = page.getByRole("alert").filter({ hasText: "Machine limit reached" });
      await expect(line).toContainText("your free plan allows 3 runners. Revoke a runner in Settings → Runners or change the plan");
      await expect(page.locator(at.field)).toHaveValue(code);
      for (const [width, height] of [[390, 844], [1440, 900]]) {
        await page.setViewportSize({ width, height });
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), `no sideways scroll at ${width}`).toBe(true);
        await page.screenshot({ path: info.outputPath(`limit-${width}.png`) });
      }

      await revokeMachineAPI(request, machines.shift()!);
      await page.locator(at.field).press("Enter");
      await page.getByRole("button", { name: "Approve", exact: true }).click();
      await expect(page.getByText("Approved. The")).toBeVisible();
    } finally {
      for (const id of machines) await revokeMachineAPI(request, id);
    }
  });
}
