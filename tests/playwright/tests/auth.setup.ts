import { test as setup, expect } from "@playwright/test";
import path from "path";

// Shared storage state file — authenticated tests reuse this session.
export const STORAGE_STATE = path.join(__dirname, "../.auth/state.json");

// E2E test user — created automatically via dev-login endpoint.
const TEST_EMAIL = "e2e-test@iamhero.dev";

setup("authenticate", async ({ request }) => {
  // POST to dev-only login endpoint to create a session.
  const resp = await request.post("/auth/dev-login", {
    data: { email: TEST_EMAIL },
  });

  expect(resp.ok()).toBeTruthy();
  const body = await resp.json();
  expect(body.status).toBe("ok");
  expect(body.userID).toBeTruthy();

  // Save the authenticated session state (cookies) for reuse.
  await request.storageState({ path: STORAGE_STATE });
});
