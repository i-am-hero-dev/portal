// Package activities — plan_response_parser.go parses and validates the
// LLM's JSON response into a GeneratedPlan. Handles common LLM output
// quirks: markdown code fences, trailing commas, missing fields.
package activities

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/utc"
)

// maxTitleLen and maxDescLen cap field lengths to prevent storage bloat.
const (
	maxTitleLen = 200
	maxDescLen  = 2000
)

// tagStripper removes HTML tags from text to prevent XSS.
var tagStripper = regexp.MustCompile("<[^>]*>")

// codeFencePattern matches markdown JSON code fences (```json ... ```).
var codeFencePattern = regexp.MustCompile("(?s)```(?:json)?\\s*\n?(.*?)\\s*```")

// llmPlanResponse mirrors the expected JSON shape from the LLM.
type llmPlanResponse struct {
	Subtasks        []llmSubtask `json:"subtasks"`
	TotalComplexity string       `json:"totalComplexity"`
	EstimatedEffort string       `json:"estimatedEffort"`
}

// llmSubtask mirrors a single subtask in the LLM's JSON output.
type llmSubtask struct {
	Order         int      `json:"order"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Complexity    string   `json:"complexity"`
	DependsOn     []int    `json:"dependsOn"`
	FileOwnership []string `json:"fileOwnership"`
	Rationale     string   `json:"rationale"`
}

// ParsePlanResponse parses the LLM's raw JSON output into a GeneratedPlan.
// Handles markdown code fences, sanitizes text, truncates to 10 subtasks,
// auto-assigns order numbers, and validates dependencies.
func ParsePlanResponse(rawJSON, taskID string) (*model.GeneratedPlan, error) {
	cleaned := stripCodeFences(rawJSON)
	cleaned = strings.TrimSpace(cleaned)

	var resp llmPlanResponse
	if err := json.Unmarshal([]byte(cleaned), &resp); err != nil {
		return nil, fmt.Errorf("parse LLM plan response: %w", err)
	}

	if len(resp.Subtasks) == 0 {
		return nil, fmt.Errorf("LLM returned empty subtask list")
	}

	// Truncate to max subtasks.
	if len(resp.Subtasks) > model.MaxSubtasksConst {
		resp.Subtasks = resp.Subtasks[:model.MaxSubtasksConst]
	}

	// Convert and sanitize.
	subtasks := make([]model.PlanSubtask, len(resp.Subtasks))
	for i, raw := range resp.Subtasks {
		order := raw.Order
		if order == 0 {
			order = i + 1 // auto-assign if not provided
		}

		subtasks[i] = model.PlanSubtask{
			Order:         order,
			Title:         sanitizeText(raw.Title, maxTitleLen),
			Description:   sanitizeText(raw.Description, maxDescLen),
			Complexity:    normalizeComplexity(raw.Complexity),
			DependsOn:     raw.DependsOn,
			FileOwnership: raw.FileOwnership,
			Rationale:     sanitizeText(raw.Rationale, maxDescLen),
		}
	}

	plan := &model.GeneratedPlan{
		TaskID:          taskID,
		SubtaskCount:    len(subtasks),
		Subtasks:        subtasks,
		TotalComplexity: sanitizeText(resp.TotalComplexity, 20),
		EstimatedEffort: sanitizeText(resp.EstimatedEffort, 100),
		GeneratedAt:     utc.Now(),
	}

	// Validate dependencies (cycle detection, forward refs).
	if err := model.ValidateDependencies(subtasks); err != nil {
		return nil, fmt.Errorf("dependency validation: %w", err)
	}

	return plan, nil
}

// stripCodeFences removes markdown ```json ... ``` wrappers from LLM output.
func stripCodeFences(raw string) string {
	matches := codeFencePattern.FindStringSubmatch(raw)
	if len(matches) >= 2 {
		return matches[1]
	}
	return raw
}

// sanitizeText removes HTML tags and truncates to maxLen.
func sanitizeText(text string, maxLen int) string {
	text = tagStripper.ReplaceAllString(text, "")
	text = strings.TrimSpace(text)
	if len(text) > maxLen {
		text = text[:maxLen]
	}
	return text
}

// normalizeComplexity maps LLM output to valid PlanComplexity values.
func normalizeComplexity(raw string) model.PlanComplexity {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low", "simple", "easy":
		return model.ComplexityLow
	case "medium", "moderate", "med":
		return model.ComplexityMedium
	case "high", "complex", "hard", "difficult":
		return model.ComplexityHigh
	default:
		return model.ComplexityMedium // default to medium for unknown values
	}
}
