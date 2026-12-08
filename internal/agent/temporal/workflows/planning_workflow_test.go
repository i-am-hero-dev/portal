package workflows

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/utc"
)

// registerPlanningActivityStubs registers stub activities for all names.
func registerPlanningActivityStubs(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(func() error { return nil }, activity.RegisterOptions{Name: updateStatusActivity})
	env.RegisterActivityWithOptions(func() (*gatherOutput, error) { return nil, nil }, activity.RegisterOptions{Name: gatherContextActivity})
	env.RegisterActivityWithOptions(func() (*llmOutput, error) { return nil, nil }, activity.RegisterOptions{Name: analyzeWithLLMActivity})
	env.RegisterActivityWithOptions(func() (*storeOutput, error) { return nil, nil }, activity.RegisterOptions{Name: generateSubtasks})
	env.RegisterActivityWithOptions(func() error { return nil }, activity.RegisterOptions{Name: publishFailureActivity})
}

func testInput() PlanningWorkflowInput {
	return PlanningWorkflowInput{
		TenantID: "test-tenant", ProjectID: "507f1f77bcf86cd799439011",
		TaskID: "507f1f77bcf86cd799439012", PlanningRunID: "507f1f77bcf86cd799439013",
	}
}

func mockHappyActivities(env *testsuite.TestWorkflowEnvironment) {
	env.OnActivity(updateStatusActivity, mock.Anything, mock.Anything).Return(nil)
	env.OnActivity(gatherContextActivity, mock.Anything, mock.Anything).Return(&gatherOutput{
		Context:          model.PlanningContext{Task: model.TaskSummary{ID: "t1", Title: "Build auth", Description: "Auth"}},
		GatherDurationMs: 100,
	}, nil)
	env.OnActivity(analyzeWithLLMActivity, mock.Anything, mock.Anything).Return(&llmOutput{
		ParsedPlan: model.GeneratedPlan{
			TaskID: "t1", SubtaskCount: 3, GeneratedAt: utc.Now(),
			Subtasks: []model.PlanSubtask{
				{Order: 1, Title: "A", Complexity: model.ComplexityLow, Rationale: "R"},
				{Order: 2, Title: "B", Complexity: model.ComplexityMedium, DependsOn: []int{1}, Rationale: "R"},
				{Order: 3, Title: "C", Complexity: model.ComplexityHigh, DependsOn: []int{2}, Rationale: "R"},
			},
		},
		TokensUsed: 1500,
	}, nil)
	env.OnActivity(generateSubtasks, mock.Anything, mock.Anything).Return(&storeOutput{SubtaskCount: 3, PlanID: bson.NewObjectID()}, nil)
}

func TestPlanningWorkflow_HappyPath_Approved(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	mockHappyActivities(env)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("plan_approval", planApprovalSignal{Approved: true})
	}, 0)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())

	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var output PlanningWorkflowOutput
	require.NoError(t, env.GetWorkflowResult(&output))
	assert.Equal(t, "approved", output.Status)
	assert.Equal(t, 3, output.SubtaskCount)
}

func TestPlanningWorkflow_Rejected(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	mockHappyActivities(env)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("plan_approval", planApprovalSignal{Approved: false})
	}, 0)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var output PlanningWorkflowOutput
	require.NoError(t, env.GetWorkflowResult(&output))
	assert.Equal(t, "rejected", output.Status)
}

func TestPlanningWorkflow_ApprovalTimeout_AutoRejects(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	mockHappyActivities(env)
	// No signal sent — timer auto-fires in test env.
	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var output PlanningWorkflowOutput
	require.NoError(t, env.GetWorkflowResult(&output))
	assert.Equal(t, "rejected", output.Status)
}

func TestPlanningWorkflow_GatherFails_StatusFailed(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	env.OnActivity(updateStatusActivity, mock.Anything, mock.Anything).Return(nil)
	env.OnActivity(gatherContextActivity, mock.Anything, mock.Anything).Return(nil, assert.AnError)
	env.OnActivity(publishFailureActivity, mock.Anything, mock.Anything).Return(nil)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
	assert.Contains(t, env.GetWorkflowError().Error(), "gather context")
}

func TestPlanningWorkflow_LLMFails_StatusFailed(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	env.OnActivity(updateStatusActivity, mock.Anything, mock.Anything).Return(nil)
	env.OnActivity(gatherContextActivity, mock.Anything, mock.Anything).Return(&gatherOutput{
		Context: model.PlanningContext{Task: model.TaskSummary{ID: "t1", Title: "T"}},
	}, nil)
	env.OnActivity(analyzeWithLLMActivity, mock.Anything, mock.Anything).Return(nil, assert.AnError)
	env.OnActivity(publishFailureActivity, mock.Anything, mock.Anything).Return(nil)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
	assert.Contains(t, env.GetWorkflowError().Error(), "LLM analysis")
}

func TestPlanningWorkflow_GenerateSubtasksFails(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	env.OnActivity(updateStatusActivity, mock.Anything, mock.Anything).Return(nil)
	env.OnActivity(gatherContextActivity, mock.Anything, mock.Anything).Return(&gatherOutput{
		Context: model.PlanningContext{Task: model.TaskSummary{ID: "t1", Title: "T"}},
	}, nil)
	env.OnActivity(analyzeWithLLMActivity, mock.Anything, mock.Anything).Return(&llmOutput{
		ParsedPlan: model.GeneratedPlan{
			TaskID: "t1", SubtaskCount: 1, GeneratedAt: utc.Now(),
			Subtasks: []model.PlanSubtask{{Order: 1, Title: "A", Complexity: model.ComplexityLow, Rationale: "R"}},
		},
	}, nil)
	env.OnActivity(generateSubtasks, mock.Anything, mock.Anything).Return(nil, assert.AnError)
	env.OnActivity(publishFailureActivity, mock.Anything, mock.Anything).Return(nil)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
	assert.Contains(t, env.GetWorkflowError().Error(), "store plan")
}

func TestPlanningWorkflow_PublishEventFails_StillCompletes(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	env.OnActivity(updateStatusActivity, mock.Anything, mock.Anything).Return(nil)
	env.OnActivity(gatherContextActivity, mock.Anything, mock.Anything).Return(nil, assert.AnError)
	env.OnActivity(publishFailureActivity, mock.Anything, mock.Anything).Return(assert.AnError)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
}

func TestPlanningWorkflow_QueryHandler_ReturnsStatus(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerPlanningActivityStubs(env)
	mockHappyActivities(env)

	// Approve signal — ensures workflow completes.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("plan_approval", planApprovalSignal{Approved: true})
	}, 0)

	env.ExecuteWorkflow((&PlanningWorkflow{}).Execute, testInput())
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())

	// Query after completion — verifies handler was registered.
	result, err := env.QueryWorkflow("planning_status")
	require.NoError(t, err)
	var status PlanningStatusQuery
	require.NoError(t, result.Get(&status))
	assert.Equal(t, "completed", status.CurrentStep)
	assert.Equal(t, 100, status.Progress)
}
