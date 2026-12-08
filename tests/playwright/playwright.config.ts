import { defineConfig } from "@playwright/test";
import path from "path";

const STORAGE_STATE = path.join(__dirname, ".auth/state.json");

export default defineConfig({
  testDir: "./tests",
  timeout: 30000,
  retries: 1,
  reporter: [["html", { open: "never" }], ["list"]],
  use: {
    baseURL: "http://localhost:3000",
    trace: "on-first-retry",
    screenshot: "only-on-failure",
  },
  projects: [
    // Setup project — authenticates and saves session state.
    {
      name: "setup",
      testMatch: /auth\.setup\.ts/,
    },
    // Unauthenticated tests — no stored session.
    {
      name: "unauthenticated",
      testMatch: /\b(health|public|auth|github-webhook)\.spec\.ts$/,
      use: { browserName: "chromium" },
    },
    // Authenticated tests — depend on setup, reuse stored session.
    // Run serially because free tier allows only 1 project — concurrent
    // create/delete causes 403 race conditions.
    {
      name: "authenticated",
      testMatch: /\b(projects|profile|billing|repositories|graph|github-install|tasks|knowledge-graph|chat|chat-ai)\.spec\.ts$/,
      dependencies: ["setup"],
      fullyParallel: false,
      use: {
        browserName: "chromium",
        storageState: STORAGE_STATE,
      },
    },
  ],
});
