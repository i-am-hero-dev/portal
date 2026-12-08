import { test, expect } from "@playwright/test";
import { createProjectAPI, deleteProjectAPI, uniqueName } from "./helpers";

// ---------------------------------------------------------------------------
// Chat AI Integration Tests (Real LLM)
//
// These tests verify end-to-end AI response behavior with a real LLM backend.
// They require ANTHROPIC_API_KEY or OPENAI_API_KEY to be configured in the
// running hub server's .env. If no LLM is configured, questions still succeed
// but produce no AI response (graceful degradation).
//
// Classification behavior (LLM-based classifier may differ from rule-based):
//   - Questions → AI response from LLM
//   - Thoughts → captured as inbox thoughts, no AI response
//   - Tasks → suggestion card, no AI response
//
// Timeouts are extended because real LLM calls take 5-15 seconds.
// The synchronous POST includes classification + LLM call, so responses
// can take 10-15 seconds total.
// ---------------------------------------------------------------------------

// Increase per-test timeout for LLM tests.
test.use({ actionTimeout: 30000 });

// Helper: create a conversation and navigate to it.
async function createConversation(
  page: import("@playwright/test").Page,
  request: import("@playwright/test").APIRequestContext,
  namePrefix: string
): Promise<{ projectId: string }> {
  const projectId = await createProjectAPI(request, uniqueName(namePrefix));

  await page.goto(`/chat?projectID=${projectId}`);
  const newChatBtn = page.locator(
    'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
  );
  await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
  await Promise.all([
    page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
    newChatBtn.first().click(),
  ]);

  return { projectId };
}

// Helper: send a message and wait for POST response.
async function sendMessage(
  page: import("@playwright/test").Page,
  content: string,
  timeout = 30000
): Promise<import("@playwright/test").APIResponse> {
  const textarea = page.locator('textarea[name="content"]');
  await expect(textarea).toBeVisible({ timeout: 5000 });
  await textarea.fill(content);

  const sendBtn = page.locator(
    'form:has(textarea[name="content"]) button[type="submit"]'
  );
  const [response] = await Promise.all([
    page.waitForResponse(
      (resp) =>
        resp.url().includes("/messages") &&
        resp.request().method() === "POST",
      { timeout }
    ),
    sendBtn.first().click(),
  ]);

  return response;
}

// Locator for AI response bubbles — matches the "AI" label inside assistant bubble.
function aiResponseLocator(page: import("@playwright/test").Page) {
  return page.locator("span.text-xs:text-is('AI')");
}

// ---------------------------------------------------------------------------
// AI Response Tests — Questions get AI answers
// ---------------------------------------------------------------------------

test.describe("Chat AI: Question → AI Response", () => {
  test.describe.configure({ timeout: 60000 });

  test("simple question gets a non-empty AI response", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIQ");

    // Use a clear, short question to minimize LLM latency.
    const question = "What is dependency injection?";
    const response = await sendMessage(page, question, 30000);
    expect(response.ok()).toBeTruthy();

    // User message should appear.
    await expect(page.locator("#chat-messages")).toContainText(
      "dependency injection",
      { timeout: 5000 }
    );

    // Classification badge should appear.
    const badge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(badge.first()).toBeVisible({ timeout: 5000 });

    // AI response should appear — the "AI" avatar span.
    const aiAvatar = aiResponseLocator(page);
    await expect(aiAvatar.first()).toBeVisible({ timeout: 5000 });

    // AI response content should be non-empty and meaningful.
    const aiContent = page.locator(".message-content").last();
    const text = await aiContent.textContent();
    expect(text).toBeTruthy();
    expect(text!.length).toBeGreaterThan(20);

    await deleteProjectAPI(request, projectId);
  });

  test("question gets classified as Question with badge", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIBadge");

    // Explicit question with question mark.
    await sendMessage(page, "How does caching work?", 30000);

    // Badge should show "Question" (both rule-based and LLM agree on "?").
    const badge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(badge.first()).toBeVisible({ timeout: 5000 });
    const badgeText = await badge.first().textContent();
    expect(badgeText?.toLowerCase()).toContain("question");

    await deleteProjectAPI(request, projectId);
  });

  test("question in Ukrainian gets classified and processed", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIUkr");

    // Short question to minimize LLM latency (10s timeout on server).
    const question = "Що таке JWT?";
    const response = await sendMessage(page, question, 30000);
    expect(response.ok()).toBeTruthy();

    // User message should appear.
    await expect(page.locator("#chat-messages")).toContainText("JWT", {
      timeout: 5000,
    });

    // Classification badge should appear — proves LLM processed the message.
    const badge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(badge.first()).toBeVisible({ timeout: 5000 });

    // AI response may or may not appear depending on LLM latency.
    // If it appears, verify it has content.
    const aiAvatar = aiResponseLocator(page);
    if ((await aiAvatar.count()) > 0) {
      const aiContent = page.locator(".message-content").last();
      const text = await aiContent.textContent();
      expect(text!.length).toBeGreaterThan(10);
    }

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Classification-Specific Behavior Tests
// ---------------------------------------------------------------------------

test.describe("Chat AI: Classification determines response type", () => {
  test.describe.configure({ timeout: 60000 });

  test("non-question message gets classification badge", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AICls");

    // Send a statement — LLM may classify as thought or task.
    await sendMessage(page, "The database queries are running slowly");

    // Message should appear with a classification badge.
    await expect(page.locator("#chat-messages")).toContainText(
      "database queries",
      { timeout: 10000 }
    );

    const badge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(badge.first()).toBeVisible({ timeout: 10000 });

    // Badge should be thought or task (not question for a statement).
    const badgeText = await badge.first().textContent();
    const isThoughtOrTask =
      badgeText?.toLowerCase().includes("thought") ||
      badgeText?.toLowerCase().includes("task");
    expect(isThoughtOrTask).toBeTruthy();

    // Should NOT have AI response (only questions get AI).
    expect(await aiResponseLocator(page).count()).toBe(0);

    await deleteProjectAPI(request, projectId);
  });

  test("action-verb message gets task suggestion card", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AITask");

    // Clear action verb message — both rule-based and LLM classify as task.
    await sendMessage(page, "Fix the broken login button");

    // Message should appear.
    await expect(page.locator("#chat-messages")).toContainText(
      "broken login button",
      { timeout: 10000 }
    );

    // Classification badge should appear.
    const badge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(badge.first()).toBeVisible({ timeout: 10000 });

    const badgeText = await badge.first().textContent();
    const isTask = badgeText?.toLowerCase().includes("task");

    // If classified as task, expect suggestion card.
    if (isTask) {
      const suggestion = page.locator("text=Create as task");
      await expect(suggestion.first()).toBeVisible({ timeout: 5000 });
    }

    // Should NOT have AI response for task/thought.
    expect(await aiResponseLocator(page).count()).toBe(0);

    await deleteProjectAPI(request, projectId);
  });

  test("mixed messages: only questions get AI responses", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIMix");

    // Send a non-question first.
    await sendMessage(page, "We need better error handling in the API");
    await expect(page.locator("#chat-messages")).toContainText(
      "error handling",
      { timeout: 10000 }
    );

    // No AI response after non-question.
    expect(await aiResponseLocator(page).count()).toBe(0);

    // Now send a question — should trigger AI response.
    await sendMessage(page, "What is error handling?", 30000);
    await expect(page.locator("#chat-messages")).toContainText(
      "error handling",
      { timeout: 5000 }
    );

    // AI response should appear ONLY for the question.
    await expect(aiResponseLocator(page).first()).toBeVisible({
      timeout: 5000,
    });
    expect(await aiResponseLocator(page).count()).toBe(1);

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// AI Response Persistence and Quality
// ---------------------------------------------------------------------------

test.describe("Chat AI: Response persistence and quality", () => {
  test.describe.configure({ timeout: 60000 });

  test("AI response persists after page reload", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIPer");

    await sendMessage(page, "What is a REST API?", 30000);

    // Wait for AI response via HTMX partial (has teal AI avatar).
    await expect(aiResponseLocator(page).first()).toBeVisible({
      timeout: 5000,
    });

    // Capture a snippet of AI response text for verification after reload.
    const aiContent = page.locator(".message-content").last();
    const originalText = await aiContent.textContent();
    expect(originalText!.length).toBeGreaterThan(20);
    // Take first 30 chars as a fingerprint.
    const fingerprint = originalText!.substring(0, 30);

    // Reload the page.
    const chatUrl = page.url();
    await page.goto(chatUrl);

    // User message should persist.
    await expect(page.locator("body")).toContainText("REST API", {
      timeout: 10000,
    });

    // AI response text should persist. On full page load, assistant messages
    // use MessageBubble (no teal avatar), so check for content instead.
    await expect(page.locator("#chat-messages")).toContainText(fingerprint, {
      timeout: 10000,
    });

    // Should have at least 2 message bubbles (user + assistant).
    const messageBubbles = page.locator("#chat-messages > div");
    expect(await messageBubbles.count()).toBeGreaterThanOrEqual(2);

    await deleteProjectAPI(request, projectId);
  });

  test("AI response has no console errors", async ({ page, request }) => {
    const { projectId } = await createConversation(page, request, "AIErr");

    const errors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(msg.text());
    });

    await sendMessage(page, "What is middleware?", 30000);

    // Wait for AI response.
    await expect(aiResponseLocator(page).first()).toBeVisible({
      timeout: 5000,
    });

    await page.waitForTimeout(2000);

    // Filter out non-JS errors.
    const jsErrors = errors.filter(
      (e) =>
        !e.includes("favicon") &&
        !e.includes("net::") &&
        !e.includes("ERR_")
    );
    expect(jsErrors).toHaveLength(0);

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Reclassify Interaction
// ---------------------------------------------------------------------------

test.describe("Chat AI: Reclassify changes classification", () => {
  test.describe.configure({ timeout: 60000 });

  test("reclassify changes badge to selected classification", async ({
    page,
    request,
  }) => {
    const { projectId } = await createConversation(page, request, "AIRcl");

    // Send any message to get a classification.
    await sendMessage(page, "The caching layer seems slow");

    // Wait for classification badge.
    const badge = page.locator(
      ".classification-badge button, [class*='classification'] button"
    );
    await expect(badge.first()).toBeVisible({ timeout: 10000 });

    // Open reclassify dropdown.
    await Promise.all([
      page.waitForResponse(
        (resp) => resp.url().includes("/reclassify-options"),
        { timeout: 5000 }
      ),
      badge.first().click(),
    ]);

    // Reclassify as question.
    const questionBtn = page.locator(
      'button[hx-vals*="question"]:has-text("Question"), .reclassify-dropdown button:has-text("Question")'
    );
    await expect(questionBtn.first()).toBeVisible({ timeout: 3000 });

    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/reclassify") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      questionBtn.first().click(),
    ]);

    // Badge should now show "question".
    const updatedBadge = page.locator(
      '.classification-badge:has-text("question"), [class*="classification"]:has-text("question")'
    );
    await expect(updatedBadge.first()).toBeVisible({ timeout: 5000 });

    await deleteProjectAPI(request, projectId);
  });
});
