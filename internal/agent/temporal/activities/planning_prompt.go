// Package activities — planning_prompt.go constructs the system and user
// prompts for the LLM-based subtask generation. The system prompt defines
// the output JSON schema; the user prompt includes task details and KG context.
package activities

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/agent/model"
)

// maxContextChars caps the user prompt length to stay within token budgets.
// ~25k tokens at ~4 chars/token = 100k chars.
const maxContextChars = 100_000

// planningSystemPrompt returns the system prompt for subtask generation.
// Prescriptive about output format to maximize JSON parse success rate.
func planningSystemPrompt() string {
	return `You are a planning agent for a software project. Given a high-level task and project context, break it down into 3-10 implementation subtasks.

RULES:
- Each subtask must have: title, description, complexity (low/medium/high), dependencies (as order numbers), fileOwnership (relevant file paths), and rationale
- Dependencies MUST reference lower-order subtasks only (a subtask can only depend on earlier ones)
- File paths in fileOwnership should match files from the provided code context
- Maximum 10 subtasks
- Order subtasks by logical implementation sequence
- Description should be actionable and specific

Respond with ONLY valid JSON (no markdown, no explanation) in this exact format:
{
  "subtasks": [
    {
      "order": 1,
      "title": "Short descriptive title",
      "description": "Detailed implementation instructions",
      "complexity": "low|medium|high",
      "dependsOn": [],
      "fileOwnership": ["path/to/file.go"],
      "rationale": "Why this subtask is needed"
    }
  ],
  "totalComplexity": "low|medium|high",
  "estimatedEffort": "human-readable estimate"
}`
}

// buildUserPrompt constructs the user prompt from task details and KG context.
// Truncates if the total exceeds maxContextChars.
func buildUserPrompt(taskTitle, taskDescription string, planCtx *model.PlanningContext) string {
	var b strings.Builder

	b.WriteString("## Task to Plan\n\n")
	fmt.Fprintf(&b, "**Title:** %s\n", taskTitle)
	fmt.Fprintf(&b, "**Description:** %s\n", taskDescription)
	if planCtx.Task.Priority != "" {
		fmt.Fprintf(&b, "**Priority:** %s\n", planCtx.Task.Priority)
	}

	// Code symbols from KG.
	if len(planCtx.CodeSymbols) > 0 {
		b.WriteString("\n## Relevant Code Symbols\n\n")
		for _, sym := range planCtx.CodeSymbols {
			fmt.Fprintf(&b, "- `%s` (%s) in `%s`", sym.SymbolName, sym.SymbolType, sym.FilePath)
			if sym.Language != "" {
				fmt.Fprintf(&b, " [%s]", sym.Language)
			}
			b.WriteString("\n")
		}
	}

	// Existing tasks for cross-task awareness.
	if len(planCtx.ExistingTasks) > 0 {
		b.WriteString("\n## Existing Tasks in Project\n\n")
		for _, t := range planCtx.ExistingTasks {
			fmt.Fprintf(&b, "- %s: %s (%s)\n", t.Key, t.Title, t.Status)
		}
	}

	// Project metadata.
	if planCtx.ProjectMeta.Name != "" {
		b.WriteString("\n## Project Info\n\n")
		fmt.Fprintf(&b, "- Name: %s\n", planCtx.ProjectMeta.Name)
		if planCtx.ProjectMeta.Description != "" {
			fmt.Fprintf(&b, "- Description: %s\n", planCtx.ProjectMeta.Description)
		}
		if planCtx.ProjectMeta.SymbolCount > 0 {
			fmt.Fprintf(&b, "- Code symbols: %d\n", planCtx.ProjectMeta.SymbolCount)
		}
		if len(planCtx.ProjectMeta.Languages) > 0 {
			fmt.Fprintf(&b, "- Languages: %s\n", strings.Join(planCtx.ProjectMeta.Languages, ", "))
		}
	}

	prompt := b.String()
	if len(prompt) > maxContextChars {
		prompt = truncateUTF8(prompt, maxContextChars)
	}
	return prompt
}

// truncateUTF8 truncates s to at most maxBytes while preserving valid UTF-8.
// It walks backward from the cut point to avoid splitting multi-byte characters.
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	// Walk backward from the cut point to find a valid rune boundary.
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}
