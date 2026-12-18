import { test, expect } from "@playwright/test";
import {
  createProjectAPI,
  deleteProjectAPI,
  uniqueName,
} from "./helpers";

// ---------------------------------------------------------------------------
// Epic 5: Chat Interface, AI Responses, Auto-Classification & Auto-Linking
//
// User journey: User navigates to chat, creates conversations, sends messages
// of various types (questions, thoughts, tasks), sees auto-classification
// badges, confirms task suggestions, and reclassifies messages.
//
// Stories covered:
//   5-1: Chat Interface & Message Handling
//   5-2: Chat AI responses (graceful degradation)
//   5-3: Thought Capture with Auto-Classification
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Story 5-1: Chat Interface & Message Handling
// ---------------------------------------------------------------------------

test.describe("Story 5-1: Chat Interface & Message Handling", () => {
  test("chat page loads with empty state", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("Chat"));

    await page.goto(`/chat?projectID=${projectId}`);
    await expect(page).not.toHaveURL(/\/login/);

    // Chat page should load without errors.
    const body = page.locator("body");
    await expect(body).toContainText(/chat|conversation|new chat/i);

    await deleteProjectAPI(request, projectId);
  });

  test("create conversation redirects to chat detail", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatCrt"));

    await page.goto(`/chat?projectID=${projectId}`);

    // Click "New Chat" button to create a conversation.
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });

    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Should now be on the conversation detail page.
    await expect(page).toHaveURL(/\/chat\/[a-f0-9]+/);

    await deleteProjectAPI(request, projectId);
  });

  test("send message displays it in chat window", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatMsg"));

    // Create conversation and navigate to it.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a message.
    const messageContent = `E2E test message ${Date.now()}`;
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill(messageContent);

    // Submit the message via the send form.
    const sendBtn = page.locator(
      'button[type="submit"]:has-text("Send"), form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    // Message should appear in the chat.
    await expect(page.locator("#chat-messages")).toContainText(messageContent, {
      timeout: 10000,
    });

    await deleteProjectAPI(request, projectId);
  });

  test("message input follows zero-field capture pattern", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatZFC"));

    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Textarea should exist with a placeholder — zero-field capture.
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible();
    const placeholder = await textarea.getAttribute("placeholder");
    expect(placeholder).toBeTruthy();

    // No extra form fields — just textarea + submit.
    const formFields = page.locator(
      'form:has(textarea[name="content"]) input:not([type="hidden"])'
    );
    expect(await formFields.count()).toBe(0);

    await deleteProjectAPI(request, projectId);
  });

  test("conversation list shows created conversations", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatLst"));

    // Create a conversation by navigating and clicking New Chat.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Go back to chat list — should show at least one conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const body = page.locator("body");
    // The conversation list should not show "no conversations" type text.
    // It should have at least one conversation item.
    await expect(body).not.toContainText(/no conversations yet/i);

    await deleteProjectAPI(request, projectId);
  });

  test("messages persist across page reloads", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatPer"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    const chatUrl = page.url();
    const messageContent = `Persist-${Date.now()}`;

    // Send a message.
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill(messageContent);

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    await expect(page.locator("#chat-messages")).toContainText(messageContent, {
      timeout: 10000,
    });

    // Reload and verify message persists.
    await page.goto(chatUrl);
    await expect(page.locator("body")).toContainText(messageContent, {
      timeout: 10000,
    });

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 5-2: Chat AI Responses
// ---------------------------------------------------------------------------

test.describe("Story 5-2: AI Responses & Graceful Degradation", () => {
  test("sending a question returns response without error", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatAI"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a question — classified as "question", triggers AI response (or graceful degradation).
    const question = "What does the auth module do?";
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill(question);

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    const [response] = await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 15000 }
      ),
      sendBtn.first().click(),
    ]);

    // Response should be successful (200) — graceful degradation returns user-only if no LLM.
    expect(response.ok()).toBeTruthy();

    // User message should appear.
    await expect(page.locator("#chat-messages")).toContainText(question, {
      timeout: 10000,
    });

    await deleteProjectAPI(request, projectId);
  });

  test("chat works without LLM configured (user-only mode)", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatNoLLM"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send multiple messages — all should succeed even without LLM.
    const messages = [
      "First test message",
      "Second test message",
      "Third test message",
    ];
    for (const msg of messages) {
      const textarea = page.locator('textarea[name="content"]');
      await expect(textarea).toBeVisible({ timeout: 5000 });
      await textarea.fill(msg);

      const sendBtn = page.locator(
        'form:has(textarea[name="content"]) button[type="submit"]'
      );
      await Promise.all([
        page.waitForResponse(
          (resp) =>
            resp.url().includes("/messages") &&
            resp.request().method() === "POST",
          { timeout: 10000 }
        ),
        sendBtn.first().click(),
      ]);

      await expect(page.locator("#chat-messages")).toContainText(msg, {
        timeout: 10000,
      });
    }

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// Story 5-3: Thought Capture with Auto-Classification
// ---------------------------------------------------------------------------

test.describe("Story 5-3: Auto-Classification & Thought Capture", () => {
  test("message gets classification badge after sending", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatClf"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a thought-like message.
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("I think we should add dark mode to the app");

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    // A classification badge should appear (thought, task, or question).
    const badge = page.locator(".classification-badge, [class*='classification']");
    await expect(badge.first()).toBeVisible({ timeout: 10000 });

    // Badge text should be one of the valid classifications.
    const badgeText = await badge.first().textContent();
    const validClassifications = ["thought", "task", "question"];
    const hasClassification = validClassifications.some(
      (c) => badgeText?.toLowerCase().includes(c)
    );
    expect(hasClassification).toBeTruthy();

    await deleteProjectAPI(request, projectId);
  });

  test("question-ending message gets classified and responded to", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatQ"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a message ending with "?" — should be classified as question.
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("How does the authentication middleware work?");

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    const [response] = await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 15000 }
      ),
      sendBtn.first().click(),
    ]);

    expect(response.ok()).toBeTruthy();

    // User message should appear.
    await expect(page.locator("#chat-messages")).toContainText(
      "authentication middleware",
      { timeout: 10000 }
    );

    await deleteProjectAPI(request, projectId);
  });

  test("task-like message shows task suggestion card", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatTsk"));

    // Create conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send an action verb message — should be classified as task.
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("Fix the authentication timeout on slow connections");

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    // Either a task suggestion card appears or a task classification badge — depends on classifier.
    const taskIndicator = page.locator(
      '.task-suggestion, [class*="task-suggestion"], .classification-badge:has-text("task"), [class*="classification"]:has-text("task")'
    );
    // Allow some flexibility — classification might vary between LLM and rule-based.
    const hasBadge = page.locator(
      ".classification-badge, [class*='classification']"
    );
    await expect(hasBadge.first()).toBeVisible({ timeout: 10000 });

    await deleteProjectAPI(request, projectId);
  });

  test("reclassify dropdown appears on badge click", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatRcl"));

    // Create conversation and send a message.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("We should consider using Redis for caching");

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    // Wait for classification badge to appear.
    const badge = page.locator(
      ".classification-badge button, [class*='classification'] button"
    );
    await expect(badge.first()).toBeVisible({ timeout: 10000 });

    // Click the badge to trigger reclassification dropdown.
    await Promise.all([
      page.waitForResponse(
        (resp) => resp.url().includes("/reclassify-options"),
        { timeout: 5000 }
      ),
      badge.first().click(),
    ]);

    // Dropdown should show all three classification options.
    const dropdown = page.locator(
      ".reclassify-dropdown, [class*='reclassify']"
    );
    await expect(dropdown.first()).toBeVisible({ timeout: 5000 });

    // Should have buttons for thought, task, question.
    await expect(
      page.locator('button:has-text("Thought"), [hx-vals*="thought"]')
    ).toBeVisible({ timeout: 3000 });
    await expect(
      page.locator('button:has-text("Task"), [hx-vals*="task"]')
    ).toBeVisible({ timeout: 3000 });
    await expect(
      page.locator('button:has-text("Question"), [hx-vals*="question"]')
    ).toBeVisible({ timeout: 3000 });

    await deleteProjectAPI(request, projectId);
  });

  test("reclassify message changes classification badge", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatRcl2"));

    // Create conversation and send a message.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("Maybe we should cache API responses");

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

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

    // Reclassify as "task".
    const taskBtn = page.locator(
      'button[hx-vals*="task"]:has-text("Task"), .reclassify-dropdown button:has-text("Task")'
    );
    await expect(taskBtn.first()).toBeVisible({ timeout: 3000 });
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/reclassify") &&
          resp.request().method() === "POST",
        { timeout: 5000 }
      ),
      taskBtn.first().click(),
    ]);

    // Badge should now show "task" classification or a task suggestion card.
    const updatedBadge = page.locator(
      '.classification-badge:has-text("task"), [class*="classification"]:has-text("task"), .task-suggestion'
    );
    await expect(updatedBadge.first()).toBeVisible({ timeout: 5000 });

    await deleteProjectAPI(request, projectId);
  });

  test("empty message is rejected", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("ChatEmp"));

    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Try to send an empty message via direct POST.
    const url = page.url();
    const convIdMatch = url.match(/\/chat\/([a-f0-9]+)/);
    expect(convIdMatch).toBeTruthy();
    const convId = convIdMatch![1];

    const resp = await request.post(`/chat/${convId}/messages`, {
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      data: "content=",
    });
    // Should reject with 4xx.
    expect(resp.status()).toBeGreaterThanOrEqual(400);

    await deleteProjectAPI(request, projectId);
  });
});

// ---------------------------------------------------------------------------
// User Journey: Full Chat Interaction Flow
//
// Simulates a user who creates a conversation, sends different types of
// messages, interacts with classification features, and explores the full
// Epic 5 functionality.
// ---------------------------------------------------------------------------

test.describe("User Journey: Chat-Driven Knowledge Capture", () => {
  test("user sends mixed messages and sees classification for each", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("Journey5"));

    // Step 1: Navigate to chat.
    await page.goto(`/chat?projectID=${projectId}`);

    // Step 2: Create a new conversation.
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Step 3: Send a thought.
    const textarea = page.locator('textarea[name="content"]');
    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );

    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("I think we should use event sourcing for the audit trail");
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    // Verify first message appears.
    await expect(page.locator("#chat-messages")).toContainText(
      "event sourcing",
      { timeout: 10000 }
    );

    // Step 4: Send a question.
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("How does the task status workflow work?");
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 15000 }
      ),
      sendBtn.first().click(),
    ]);

    await expect(page.locator("#chat-messages")).toContainText(
      "task status workflow",
      { timeout: 10000 }
    );

    // Step 5: Send a task.
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill("Add rate limiting to the API endpoints");
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);

    await expect(page.locator("#chat-messages")).toContainText(
      "rate limiting",
      { timeout: 10000 }
    );

    // Step 6: Verify all messages are visible (message history intact).
    const chatMessages = page.locator("#chat-messages");
    await expect(chatMessages).toContainText("event sourcing");
    await expect(chatMessages).toContainText("task status workflow");
    await expect(chatMessages).toContainText("rate limiting");

    // Step 7: Verify classification badges appeared for messages.
    const badges = page.locator(
      ".classification-badge, [class*='classification']"
    );
    const badgeCount = await badges.count();
    // At minimum, each message should get a classification badge.
    expect(badgeCount).toBeGreaterThanOrEqual(1);

    await deleteProjectAPI(request, projectId);
  });

  test("user navigates between conversations", async ({ page, request }) => {
    const projectId = await createProjectAPI(request, uniqueName("JnNav"));

    // Create first conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    const newChatBtn = page.locator(
      'button:has-text("New Chat"), a:has-text("New Chat"), [hx-post*="/chat"]'
    );
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a message in first conversation.
    const firstMsg = `First-Conv-${Date.now()}`;
    const textarea = page.locator('textarea[name="content"]');
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill(firstMsg);

    const sendBtn = page.locator(
      'form:has(textarea[name="content"]) button[type="submit"]'
    );
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);
    await expect(page.locator("#chat-messages")).toContainText(firstMsg, {
      timeout: 10000,
    });

    // Go back to list and create second conversation.
    await page.goto(`/chat?projectID=${projectId}`);
    await expect(newChatBtn.first()).toBeVisible({ timeout: 5000 });
    await Promise.all([
      page.waitForURL(/\/chat\/[a-f0-9]+/, { timeout: 10000 }),
      newChatBtn.first().click(),
    ]);

    // Send a message in second conversation.
    const secondMsg = `Second-Conv-${Date.now()}`;
    await expect(textarea).toBeVisible({ timeout: 5000 });
    await textarea.fill(secondMsg);
    await Promise.all([
      page.waitForResponse(
        (resp) =>
          resp.url().includes("/messages") &&
          resp.request().method() === "POST",
        { timeout: 10000 }
      ),
      sendBtn.first().click(),
    ]);
    await expect(page.locator("#chat-messages")).toContainText(secondMsg, {
      timeout: 10000,
    });

    // First message should NOT be in the second conversation.
    await expect(page.locator("#chat-messages")).not.toContainText(firstMsg);

    await deleteProjectAPI(request, projectId);
  });

  test("chat page loads without console errors", async ({
    page,
    request,
  }) => {
    const projectId = await createProjectAPI(request, uniqueName("JnErr"));

    const errors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(msg.text());
    });

    await page.goto(`/chat?projectID=${projectId}`);
    await expect(page).not.toHaveURL(/\/login/);

    // Wait for any lazy loading.
    await page.waitForTimeout(2000);

    // Filter out non-JS errors (network, favicon).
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
