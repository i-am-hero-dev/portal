// covers: internal/runner/views/runs* internal/runner/views/response.go internal/runner/views/session*
import type { APIRequestContext, APIResponse } from "@playwright/test";
import { expect, test } from "./user";
import { createProjectAPI, createTaskAPI, pairRunnerAPI, revokeMachineAPI, uniqueName } from "./helpers";

// Step 5 of docs/runner-codex.md in the browser. The two machines are played by
// the test: they speak the runner's own protocol to the hub, and no agent works.
// The other half, a real Codex session made from a leased run, is
// TestHostedCodexRestart. A new user, so nothing is shared with other tests.
test.use({ storageState: { cookies: [], origins: [] } });

const PIPELINE = "codex-session@v1";
const lower = (prefix: string): string => uniqueName(prefix).toLowerCase();

// runnerPost sends one request of a machine. epoch is the lease it holds: 0 before
// it has one, which says that it can host a session.
function runnerPost(request: APIRequestContext, token: string, path: string, epoch: number, data: object = {}): Promise<APIResponse> {
  return request.post(`/api/runner/v1/${path}`, {
    headers: { Authorization: `Bearer ${token}`, "X-Run-Lease-Epoch": String(epoch) },
    data,
    timeout: 45000, // an empty lease is held open for 25 seconds
  });
}

test("Run on the task page starts a Codex session on the chosen machine", async ({ page }) => {
  test.setTimeout(120000);
  const request = page.request;
  expect((await request.post("/auth/dev-login", { data: { email: `${lower("codex")}@example.com` } })).ok()).toBe(true);
  const project = await createProjectAPI(request, uniqueName("Codx"));
  const task = await createTaskAPI(request, project, "Say hello from a hosted session", { description: "Answer with one word." });

  // Both can do the run, so only the choice on the page keeps the other one from it.
  const able = { pipelines: ["auto@v1", PIPELINE], maxRuns: 1 };
  const [chosenName, otherName] = [lower("studio"), lower("laptop")];
  const machines: string[] = [];
  try {
    const other = await pairRunnerAPI(request, otherName, undefined, able);
    machines.push(other.id);
    const chosen = await pairRunnerAPI(request, chosenName, undefined, able);
    machines.push(chosen.id);

    await page.goto(`/tasks/${task.id}`);
    await expect(page.getByTestId("runs-why")).toBeVisible();
    for (const tag of ["agent", `pipeline:${PIPELINE}`]) {
      await page.locator("#task-tag-input").fill(tag);
      await page.getByRole("button", { name: "Add tag", exact: true }).click();
      await expect(page.locator("#task-tags").getByRole("link", { name: tag, exact: true })).toBeVisible();
    }
    await page.locator("#task-runs-runner").selectOption({ value: chosen.id });
    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: "Run agent", exact: true }).click();
    await expect(page.locator("#task-runs-stop")).toBeVisible();

    // The other machine asks first and alone: a run that lost the choice would go to it.
    // The answers are not printed: a leased run carries a token.
    const refused = await runnerPost(request, other.token, "lease", 0);
    expect(refused.status(), `${otherName} is not given the run`).toBe(204);

    const leased = await runnerPost(request, chosen.token, "lease", 0);
    expect(leased.status(), `${chosenName} gets the run`).toBe(200);
    const run = await leased.json();
    expect({ task: run.taskKey, mode: run.mode, pipeline: run.pipeline }).toEqual({ task: task.key, mode: "auto", pipeline: PIPELINE });
    // What the machine needs to host the session and to give it the task.
    expect(run.leaseEpoch).toBeGreaterThan(0);
    expect(run.taskData).toContain("Answer with one word.");

    const report = await runnerPost(request, chosen.token, `runs/${run.id}/report`, run.leaseEpoch, { state: "running" });
    expect(report.ok(), await report.text()).toBe(true);
    await expect(page.locator("#task-runs")).toContainText(chosenName);
    await page.locator("#task-runs-session").click();
    await expect(page).toHaveURL(new RegExp(`/runner-sessions/${run.id}$`));
    const session = page.locator("#runner-session");
    await expect(page.locator("main")).toContainText(task.key);
    await expect(page.locator("main")).toContainText(chosenName);

    // The page is open already: the reply comes to it without a reload.
    const reply = "Hello from the hosted session.";
    await expect(session).not.toContainText(reply);
    const sent = await runnerPost(request, chosen.token, `runs/${run.id}/events`, run.leaseEpoch, {
      lastSeq: 2,
      events: [{ seq: 1, kind: "started" }, { seq: 2, kind: "text", text: reply }].map((e) => ({ ...e, time: new Date().toISOString() })),
    });
    expect(sent.ok(), await sent.text()).toBe(true);
    await expect(session.getByText(reply)).toBeVisible();
  } finally {
    for (const id of machines) await revokeMachineAPI(request, id);
  }
});
