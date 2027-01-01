// Package activities — analyze_with_llm.go implements the LLM analysis activity
// that sends task details + KG context to the LLM and receives a structured
// plan with subtasks, dependencies, and file ownership.
package activities

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// AnalyzeWithLLMActivityName is the registered Temporal activity name.
const AnalyzeWithLLMActivityName = "agent.analyze-with-llm"

// llmMaxTokens is the max output tokens for plan generation.
const llmMaxTokens = 4096

// llmTemperature is set low for deterministic, structured output.
const llmTemperature = 0.3

// AnalyzeWithLLMInput holds the parameters for LLM analysis.
type AnalyzeWithLLMInput struct {
	TaskID          string                `json:"taskID"`
	TaskTitle       string                `json:"taskTitle"`
	TaskDescription string                `json:"taskDescription"`
	Context         model.PlanningContext `json:"context"`
}

// AnalyzeWithLLMOutput holds the parsed plan and LLM metadata.
type AnalyzeWithLLMOutput struct {
	RawResponse        string              `json:"rawResponse"`
	ParsedPlan         model.GeneratedPlan `json:"parsedPlan"`
	TokensUsed         int64               `json:"tokensUsed"`
	ProviderUsed       string              `json:"providerUsed"`
	AnalysisDurationMs int64               `json:"analysisDurationMs"`
}

// analyzeWithLLM calls the LLM with task context and parses the response
// into a validated GeneratedPlan. Records heartbeat every 10s during the
// LLM call which can take 15-25s for complex plans.
func (a *PlanningActivities) analyzeWithLLM(
	ctx context.Context, input AnalyzeWithLLMInput, //nolint:gocritic // Temporal activity input must be value type
) (*AnalyzeWithLLMOutput, error) {
	start := utc.Now()

	systemPrompt := planningSystemPrompt()
	userPrompt := buildUserPrompt(input.TaskTitle, input.TaskDescription, &input.Context)

	// Heartbeat goroutine for long LLM calls.
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				activity.RecordHeartbeat(ctx, "waiting for LLM response")
			}
		}
	}()

	resp, err := a.llmClient.Complete(ctx, &llmmodel.CompletionRequest{
		SystemPrompt: systemPrompt,
		Messages: []llmmodel.Message{
			{Role: llmmodel.RoleUser, Content: userPrompt},
		},
		MaxTokens:   llmMaxTokens,
		Temperature: llmTemperature,
	})
	close(done)

	if err != nil {
		return nil, fmt.Errorf("LLM completion: %w", err)
	}

	// Parse and validate the response.
	plan, err := ParsePlanResponse(resp.Content, input.TaskID)
	if err != nil {
		logctx.L(ctx, a.log).Warn("LLM response parse failed",
			zap.Error(err),
			zap.String("rawResponse", truncate(resp.Content, 500)),
		)
		return nil, fmt.Errorf("parse plan response: %w", err)
	}

	duration := utc.Now().Sub(start)
	totalTokens := resp.Usage.InputTokens + resp.Usage.OutputTokens

	logctx.L(ctx, a.log).Info("LLM analysis complete",
		zap.String("taskID", input.TaskID),
		zap.Int("subtaskCount", plan.SubtaskCount),
		zap.Int64("tokensUsed", totalTokens),
		zap.String("provider", string(resp.Provider)),
		zap.Duration("duration", duration),
	)

	return &AnalyzeWithLLMOutput{
		RawResponse:        resp.Content,
		ParsedPlan:         *plan,
		TokensUsed:         totalTokens,
		ProviderUsed:       string(resp.Provider),
		AnalysisDurationMs: duration.Milliseconds(),
	}, nil
}

// truncate limits a string to maxLen chars for safe logging.
func truncate(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}
