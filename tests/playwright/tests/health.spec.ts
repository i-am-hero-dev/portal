// covers nothing that a view draws
import { test, expect } from "@playwright/test";

test.describe("Health & Infrastructure", () => {
  test("healthz returns OK", async ({ request }) => {
    const resp = await request.get("/healthz");
    expect(resp.ok()).toBeTruthy();
    const body = await resp.json();
    expect(body.status).toBe("ok");
  });

  test("version endpoint returns build info", async ({ request }) => {
    const resp = await request.get("/version");
    expect(resp.ok()).toBeTruthy();
    const body = await resp.json();
    expect(body.data).toHaveProperty("gitCommit");
    expect(body.data).toHaveProperty("gitBranch");
  });
});
