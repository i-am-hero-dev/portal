import { defineConfig } from "@playwright/test";
import os from "node:os";

const unauthenticated = /\b(health|public|auth)\.spec\.ts$/;

export default defineConfig({
  testDir: "./tests",
  // Several browsers share the machine: a long test takes close to 30 s in WebKit.
  timeout: 60000,
  retries: 1,
  // Each worker has a user of its own (tests/user.ts), so tests run at the same time,
  // also those of one file. One for each processor, as far as the memory goes (a browser
  // takes about 600 MB, half of the memory is left to the rest), and no more than eight.
  fullyParallel: true,
  workers: Number(process.env.E2E_WORKERS) || Math.max(1, Math.min(8, os.availableParallelism(), Math.floor(os.totalmem() / 2 / 600e6))),
  reporter: [["html", { open: "never" }], ["list"]],
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://localhost:3000",
    // Kept for every failure, the first one too: a rare one may not come again.
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [
    // Unauthenticated tests — no stored session.
    {
      name: "unauthenticated",
      testMatch: unauthenticated,
      use: { browserName: "chromium" },
    },
    // Signed in, each worker as its own user.
    {
      name: "authenticated",
      testIgnore: unauthenticated,
      use: {
        browserName: "chromium",
      },
    },
    // Safari's engine, for the inline editors: it does not focus a pressed button,
    // so leaving a field differs there. And for the open fold of the Release card and the list of sessions:
    // Safari does not hold the page still when something above it grows. Needs `npm run install-browsers`.
    {
      name: "webkit",
      testMatch: /\b(task-head|release-card|session-panel)\.spec\.ts$/,
      use: {
        browserName: "webkit",
      },
    },
  ],
});
