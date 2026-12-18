// Package activities — analyze_with_llm_test.go tests the analyzeWithLLM
// activity which sends task context to an LLM and parses the structured
// plan response. Uses Temporal's test activity environment to provide a
// valid activity context for heartbeat recording.
package activities

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
)

// --- inline mocks for analyze_with_llm tests ---

// mockLLMAnalyze implements llm.Client with configurable response/error.
// Unlike the no-op mockLLMClient in config tests, this captures the request
// and returns test-controlled responses.
type mockLLMAnalyze struct {
	response *llmmodel.CompletionResponse
	err      error
	lastReq  *llmmodel.CompletionRequest
}

var _ llm.Client = (*mockLLMAnalyze)(nil)

func (m *mockLLMAnalyze) Complete(_ context.Context, req *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	m.lastReq = req
	return m.response, m.err
}

func (m *mockLLMAnalyze) StreamComplete(_ context.Context, _ *llmmodel.CompletionRequest, _ llmmodel.StreamCallback) (*llmmodel.StreamResult, error) {
	return nil, fmt.Errorf("not implemented in test")
}

func (m *mockLLMAnalyze) Close() error { return nil }

// validLLMJSON returns a well-formed JSON plan response the LLM would produce.
func validLLMJSON() string {
	return `{
  "subtasks": [
    {
      "order": 1,
      "title": "Define data models",
      "description": "Create the domain models for the feature",
      "complexity": "low",
      "dependsOn": [],
      "fileOwnership": ["internal/model/feature.go"],
      "rationale": "Models must exist before any logic"
    },
    {
      "order": 2,
      "title": "Implement service layer",
      "description": "Add business logic on top of the models",
      "complexity": "medium",
      "dependsOn": [1],
      "fileOwnership": ["internal/service/feature.go"],
      "rationale": "Service depends on models"
    }
  ],
  "totalComplexity": "medium",
  "estimatedEffort": "3 hours"
}`
}

// validAnalyzeInput returns a minimal AnalyzeWithLLMInput for testing.
func validAnalyzeInput() AnalyzeWithLLMInput {
	return AnalyzeWithLLMInput{
		TaskID:          "task-abc",
		TaskTitle:       "Add user notifications",
		TaskDescription: "Implement email and in-app notifications",
		Context: model.PlanningContext{
			Task: model.TaskSummary{
				ID:     "task-abc",
				Title:  "Add user notifications",
				Status: "open",
			},
		},
	}
}

// newTestActivities creates a PlanningActivities with the given LLM mock.
func newTestActivities(t *testing.T, client llm.Client) *PlanningActivities {
	t.Helper()
	return &PlanningActivities{
		llmClient: client,
		log:       zaptest.NewLogger(t),
	}
}

// runAnalyzeWithLLM executes the activity in a Temporal test environment
// so activity.RecordHeartbeat does not panic from the heartbeat goroutine.
func runAnalyzeWithLLM(
	t *testing.T,
	acts *PlanningActivities,
	input AnalyzeWithLLMInput, //nolint:gocritic // Temporal test env requires value, not pointer
) (*AnalyzeWithLLMOutput, error) {
	t.Helper()

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(acts.analyzeWithLLM, activity.RegisterOptions{
		Name: AnalyzeWithLLMActivityName,
	})

	val, err := env.ExecuteActivity(acts.analyzeWithLLM, input)
	if err != nil {
		return nil, err
	}

	var out AnalyzeWithLLMOutput
	require.NoError(t, val.Get(&out))
	return &out, nil
}

func TestAnalyzeWithLLM_HappyPath_ReturnsParsedPlan(t *testing.T) {
	mock := &mockLLMAnalyze{
		response: &llmmodel.CompletionResponse{
			Content:  validLLMJSON(),
			Provider: llmmodel.ProviderAnthropic,
			Usage:    llmmodel.Usage{InputTokens: 500, OutputTokens: 200},
		},
	}
	acts := newTestActivities(t, mock)
	input := validAnalyzeInput()

	out, err := runAnalyzeWithLLM(t, acts, input)

	require.NoError(t, err)
	require.NotNil(t, out)

	// Verify parsed plan fields.
	assert.Equal(t, 2, out.ParsedPlan.SubtaskCount)
	assert.Equal(t, "task-abc", out.ParsedPlan.TaskID)
	assert.Equal(t, "Define data models", out.ParsedPlan.Subtasks[0].Title)
	assert.Equal(t, model.ComplexityLow, out.ParsedPlan.Subtasks[0].Complexity)
	assert.Equal(t, []int{1}, out.ParsedPlan.Subtasks[1].DependsOn)

	// Verify metadata.
	assert.Equal(t, int64(700), out.TokensUsed)
	assert.Equal(t, "anthropic", out.ProviderUsed)
	assert.Equal(t, validLLMJSON(), out.RawResponse)
	assert.Greater(t, out.AnalysisDurationMs, int64(-1))

	// Verify request was constructed with correct parameters.
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, llmMaxTokens, mock.lastReq.MaxTokens)
	assert.InDelta(t, llmTemperature, mock.lastReq.Temperature, 0.001)
	assert.NotEmpty(t, mock.lastReq.SystemPrompt)
	require.Len(t, mock.lastReq.Messages, 1)
	assert.Equal(t, llmmodel.RoleUser, mock.lastReq.Messages[0].Role)
	assert.Contains(t, mock.lastReq.Messages[0].Content, "Add user notifications")
}

func TestAnalyzeWithLLM_LLMReturnsMarkdownWrapped(t *testing.T) {
	wrappedJSON := "```json\n" + validLLMJSON() + "\n```"
	mock := &mockLLMAnalyze{
		response: &llmmodel.CompletionResponse{
			Content:  wrappedJSON,
			Provider: llmmodel.ProviderOpenAI,
			Usage:    llmmodel.Usage{InputTokens: 300, OutputTokens: 150},
		},
	}
	acts := newTestActivities(t, mock)

	out, err := runAnalyzeWithLLM(t, acts, validAnalyzeInput())

	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, 2, out.ParsedPlan.SubtaskCount)
	assert.Equal(t, "Define data models", out.ParsedPlan.Subtasks[0].Title)
	assert.Equal(t, "openai", out.ProviderUsed)
}

func TestAnalyzeWithLLM_LLMError_ReturnsError(t *testing.T) {
	mock := &mockLLMAnalyze{
		err: fmt.Errorf("rate limit exceeded"),
	}
	acts := newTestActivities(t, mock)

	out, err := runAnalyzeWithLLM(t, acts, validAnalyzeInput())

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "LLM completion")
}

func TestAnalyzeWithLLM_InvalidJSON_ReturnsError(t *testing.T) {
	mock := &mockLLMAnalyze{
		response: &llmmodel.CompletionResponse{
			Content:  "This is not JSON at all, just random text",
			Provider: llmmodel.ProviderAnthropic,
			Usage:    llmmodel.Usage{InputTokens: 100, OutputTokens: 50},
		},
	}
	acts := newTestActivities(t, mock)

	out, err := runAnalyzeWithLLM(t, acts, validAnalyzeInput())

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "parse plan response")
}

func TestAnalyzeWithLLM_EmptyResponse_ReturnsError(t *testing.T) {
	// LLM returns valid JSON but with an empty subtasks array.
	mock := &mockLLMAnalyze{
		response: &llmmodel.CompletionResponse{
			Content:  `{"subtasks": [], "totalComplexity": "low", "estimatedEffort": "0h"}`,
			Provider: llmmodel.ProviderAnthropic,
			Usage:    llmmodel.Usage{InputTokens: 100, OutputTokens: 20},
		},
	}
	acts := newTestActivities(t, mock)

	out, err := runAnalyzeWithLLM(t, acts, validAnalyzeInput())

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "empty subtask list")
}
