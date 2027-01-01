// covers: internal/attachment internal/assistant internal/task/views/task_form*
import { createServer } from "node:http";
import type { Page } from "@playwright/test";
import { expect, test } from "./user";
import { callToolAPI, createProjectAPI, createTaskAPI, deleteProjectAPI, uniqueName, uploadAPI } from "./helpers";

// Files go straight to the object storage; the hub only signs and checks. A hub
// without a storage cannot show that. The clean hub of `make e2e-fresh` has one
// (E2E_DIRECT_UPLOADS): there these tests run and may not be skipped.
test.describe("Direct uploads", () => {
  let projectId: string;
  let task: { id: string; key: string };

  test.beforeEach(async ({ request }) => {
    projectId = await createProjectAPI(request, uniqueName("Upl"));
    task = await createTaskAPI(request, projectId, "UploadTask");
    const link = await callToolAPI(request, "attachment_upload_url", { task_key: task.key });
    if (process.env.E2E_DIRECT_UPLOADS) expect(link.prepare_url, "this hub offers direct uploads").toBeTruthy();
    test.skip(!link.prepare_url, "This hub has no object storage");
  });
  test.afterEach(async ({ request }) => {
    await deleteProjectAPI(request, projectId);
  });

  test("an agent attaches a file and publishes a page", async ({ page, request }) => {
    test.slow(); // two uploads, each may wait for its check
    const { file } = await uploadAPI(request, "attachment_upload_url", { task_key: task.key }, { name: "notes.md", mimeType: "text/markdown", body: "# Café ✓\n" });
    expect(file.name).toBe("notes.md");
    const { page: published } = await uploadAPI(request, "page_upload_url", { task_key: task.key, title: "Pick one" }, {
      name: "page.html", mimeType: "text/html", body: "<!doctype html><title>Pick</title><p>hello from the storage</p>",
    });
    expect(published.version).toBe(1);

    await page.goto(`/tasks/${task.id}`);
    await page.locator("#task-attachments summary", { hasText: "notes.md" }).click();
    await expect(page.locator("#task-attachments")).toContainText("Café ✓");
    await page.locator("#task-pages details summary").click();
    await expect(page.frameLocator("#task-pages iframe").getByText("hello from the storage")).toBeVisible();
  });

  test("a person adds a file on the task page", async ({ page, baseURL }) => {
    await page.goto(`/tasks/${task.id}`);
    const panel = page.locator("#task-attachments");
    const url = await panel.getAttribute("data-attach-url");
    const sent: string[] = [];
    page.on("request", (r) => {
      const at = new URL(r.url());
      if (r.method() === "PUT") sent.push(at.origin === new URL(baseURL!).origin ? "PUT hub" : "PUT storage");
      if (r.method() === "POST" && at.pathname === url) sent.push("POST the file to the hub");
    });
    await panel.locator('input[type="file"]').setInputFiles({ name: "todo.txt", mimeType: "text/plain", buffer: Buffer.from("milk\n") });
    await expect(panel.locator("summary", { hasText: "todo.txt" })).toBeVisible({ timeout: 20000 });
    expect(sent).toEqual(["PUT storage"]);
  });

  // hubBodies collects what the page posts to the hub, to see that no file is in it.
  function hubBodies(page: Page, path: string) {
    const bodies: string[] = [];
    page.on("request", (r) => {
      if (r.method() === "POST" && new URL(r.url()).pathname === path) bodies.push(r.postDataBuffer()?.toString("latin1") ?? "");
    });
    return bodies;
  }

  test("a new task gets its file, a refused one keeps the form", async ({ page }) => {
    test.slow();
    const bodies = hubBodies(page, "/tasks");
    await page.goto(`/tasks/new?projectID=${projectId}`);
    await page.locator("#title").fill("Buy milk");
    await page.locator("#description").fill("two bottles");
    const picker = page.locator("#task-files");
    await picker.setInputFiles({ name: "tool.exe", mimeType: "application/octet-stream", buffer: Buffer.from([77, 90, 0, 1]) });
    await page.getByRole("button", { name: "Create task" }).click();
    await expect(page.getByRole("alert").filter({ hasText: "tool.exe was not attached: attach images" })).toBeVisible({ timeout: 20000 });
    await expect(page.locator("#title")).toHaveValue("Buy milk");
    await expect(page.locator("#description")).toHaveValue("two bottles");
    expect(bodies, "nothing was created").toEqual([]);
    const clear = page.getByRole("button", { name: "Remove the picked files" });
    await clear.click();
    await expect(clear).toBeHidden();
    expect(await picker.evaluate((el: HTMLInputElement) => el.files!.length)).toBe(0);

    await picker.setInputFiles({ name: "list.txt", mimeType: "text/plain", buffer: Buffer.from("oat milk only\n") });
    // A slow answer: another press meanwhile must not make a second task.
    await page.route("**/tasks", async (route) => {
      await new Promise((r) => setTimeout(r, 1000));
      await route.continue();
    });
    await page.getByRole("button", { name: "Create task" }).click();
    await expect(page.locator("#task-files-hint")).toHaveText("files sent, saving…", { timeout: 20000 });
    await page.locator("#title").press("Enter");
    await page.waitForURL(/\/tasks\/[a-f0-9]{24}$/, { timeout: 20000 });
    await expect(page.locator("#task-attachments summary", { hasText: "list.txt" })).toBeVisible();
    expect(bodies).toHaveLength(1);
    expect(bodies[0]).toContain('name="upload"');
    expect(bodies[0]).not.toContain("list.txt");
  });

  test("a file that does not reach the storage stops the new task until the next try", async ({ page, baseURL }) => {
    let down = true;
    await page.route((u) => u.origin !== new URL(baseURL!).origin, (route) => (down && route.request().method() === "PUT" ? route.abort() : route.continue()));
    const bodies = hubBodies(page, "/tasks");
    await page.goto(`/tasks/new?projectID=${projectId}`);
    await page.locator("#title").fill("Buy milk");
    await page.locator("#task-files").setInputFiles({ name: "list.txt", mimeType: "text/plain", buffer: Buffer.from("oat milk only\n") });
    const create = page.getByRole("button", { name: "Create task" });
    await create.click();
    await expect(page.getByRole("alert").filter({ hasText: "list.txt was not attached: it did not reach the file storage; try again" })).toBeVisible();
    await expect(page.locator("#title")).toHaveValue("Buy milk");
    expect(bodies, "the hub gets no bytes in its place").toEqual([]);

    down = false;
    await create.click();
    await page.waitForURL(/\/tasks\/[a-f0-9]{24}$/, { timeout: 20000 });
    await expect(page.locator("#task-attachments summary", { hasText: "list.txt" })).toBeVisible();
    expect(bodies).toHaveLength(1);
    expect(bodies[0]).toContain('name="upload"');
  });

  // slowFiles holds the first step of an upload until go is called.
  async function slowFiles(page: Page): Promise<() => void> {
    let go = () => {};
    const gate = new Promise<void>((r) => (go = r));
    await page.route("**/attachments/direct", async (route) => {
      await gate;
      await route.continue();
    });
    return go;
  }

  test("what the person does while the files are sent leaves no locked form", async ({ page }) => {
    const file = { name: "list.txt", mimeType: "text/plain", buffer: Buffer.from("oat milk only\n") };
    const bodies = hubBodies(page, "/tasks");
    const open = async () => {
      await page.goto(`/tasks/new?projectID=${projectId}`);
      await page.locator("#title").fill("Buy milk");
      await page.locator("#task-files").setInputFiles(file);
    };
    const create = page.getByRole("button", { name: "Create task" });

    // The title is emptied: the form says so and can be sent again.
    let go = await slowFiles(page);
    await open();
    await create.click();
    await expect(create).toBeDisabled();
    await page.locator("#title").fill("");
    go();
    await expect(create).toBeEnabled({ timeout: 20000 });
    expect(bodies).toEqual([]);
    await page.unrouteAll();

    // The person leaves, but the next page does not come: nothing is created.
    go = await slowFiles(page);
    await open();
    await create.click();
    await expect(create).toBeDisabled();
    await page.locator("form[data-holding]").evaluate((f: HTMLElement) => (f.dataset.left = "1")); // what "leave" sets
    go();
    await expect(create).toBeEnabled({ timeout: 20000 });
    expect(bodies).toEqual([]);
    await create.click();
    await page.waitForURL(/\/tasks\/[a-f0-9]{24}$/, { timeout: 20000 });
    expect(bodies).toHaveLength(1);
    await page.unrouteAll();

    if (!process.env.ASSISTANT_URL) return;
    // The files of a chat message without text are cleared.
    go = await slowFiles(page);
    await page.goto(`/tasks/${task.id}`);
    await page.locator("#stab-assistant").click();
    const chat = page.locator("#assistant");
    await chat.locator('input[type="file"]').setInputFiles(file);
    const send = chat.getByRole("button", { name: "Send" });
    await send.click();
    await expect(send).toBeDisabled();
    await chat.getByRole("button", { name: "Remove the picked files" }).click();
    go();
    await expect(send).toBeEnabled({ timeout: 20000 });
  });

  // A hub without a storage draws its pickers without data-hold-url.
  test("files that go with the form: the refused one of two is named", async ({ page }) => {
    const long = "a".repeat(81) + ".txt";
    const good = { name: long, mimeType: "text/plain", buffer: Buffer.from("oat milk only\n") };
    const bad = { name: "bad.exe", mimeType: "application/octet-stream", buffer: Buffer.from([77, 90, 0, 1]) };
    const plain = (el: HTMLElement) => el.removeAttribute("data-hold-url");
    await page.goto(`/tasks/${task.id}`);
    if (process.env.ASSISTANT_URL) {
      await page.locator("#stab-assistant").click();
      const chat = page.locator("#assistant");
      await chat.locator("textarea").fill("what is in it?");
      await chat.locator('input[type="file"]').evaluate(plain);
      await chat.locator('input[type="file"]').setInputFiles([good, bad]);
      await chat.getByRole("button", { name: "Send" }).click();
      await expect(chat.getByRole("alert")).toContainText("bad.exe was not attached: attach images");
      await expect(chat.locator("textarea")).toHaveValue("what is in it?");
    }

    await page.goto(`/tasks/new?projectID=${projectId}`);
    await page.locator("#title").fill("Buy milk");
    const picker = page.locator("#task-files");
    await picker.evaluate(plain);
    await picker.setInputFiles([good, bad]);
    await page.getByRole("button", { name: "Create task" }).click();
    await expect(page.getByRole("alert").filter({ hasText: "bad.exe was not attached: attach images" })).toBeVisible();
    await expect(page.locator("#title")).toHaveValue("Buy milk");
    await picker.setInputFiles([good]);
    await page.getByRole("button", { name: "Create task" }).click();
    await page.waitForURL(/\/tasks\/[a-f0-9]{24}$/);
    await expect(page.locator("#task-attachments summary", { hasText: "a".repeat(70) }), "the stored name is shortened").toBeVisible();
  });

  test("a file of a chat message reaches the assistant", async ({ page }) => {
    test.skip(!process.env.ASSISTANT_URL, "This hub has no assistant");
    test.slow();
    // The assistant's side of a turn: it keeps the request and answers.
    let turn: { prompt: string; files?: { name: string; data: string }[] } | undefined;
    const runner = createServer((req, res) => {
      let body = "";
      req.on("data", (d) => (body += d));
      req.on("end", () => {
        turn = JSON.parse(body);
        res.end('{"type":"text","text":"I read it"}\n{"type":"done"}\n');
      });
    });
    await new Promise<void>((ready) => runner.listen(+new URL(process.env.ASSISTANT_URL!).port, "127.0.0.1", ready));
    try {
      const bodies = hubBodies(page, `/tasks/${task.id}/assistant`);
      await page.goto(`/tasks/${task.id}`);
      await page.locator("#stab-assistant").click();
      const chat = page.locator("#assistant");
      await chat.locator("textarea").fill("what is in it?");
      await chat.locator('input[type="file"]').setInputFiles({ name: "tool.exe", mimeType: "application/octet-stream", buffer: Buffer.from([77, 90, 0, 1]) });
      await chat.getByRole("button", { name: "Send" }).click();
      await expect(chat.getByRole("alert")).toContainText("tool.exe was not attached: attach images", { timeout: 20000 });
      await expect(chat.locator("textarea")).toHaveValue("what is in it?");
      expect(bodies).toEqual([]);
      // Somebody changes the task: what is being written stays.
      await page.evaluate(() => document.body.dispatchEvent(new CustomEvent("task-changed", { bubbles: true })));
      await page.waitForTimeout(500);
      await expect(chat.locator("textarea")).toHaveValue("what is in it?");

      await chat.locator('input[type="file"]').setInputFiles({ name: "list.txt", mimeType: "text/plain", buffer: Buffer.from("oat milk only\n") });
      await chat.getByRole("button", { name: "Send" }).click();
      await expect(chat).toContainText("I read it", { timeout: 20000 });
      await expect(chat.getByRole("link", { name: "list.txt" })).toBeVisible();
      expect(bodies).toHaveLength(1);
      // The body of a form that carries a file reads as empty here, so the token must be seen.
      expect(bodies[0]).toMatch(/\bupload\b/);
      expect(bodies[0]).not.toContain("list.txt");
      expect(turn!.files!.map((f) => [f.name, Buffer.from(f.data, "base64").toString()])).toEqual([["list.txt", "oat milk only\n"]]);
    } finally {
      runner.closeAllConnections();
      await new Promise((closed) => runner.close(closed));
    }
  });
});
