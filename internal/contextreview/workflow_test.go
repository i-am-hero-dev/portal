package contextreview

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/temporaltest"
)

func TestWorkflow_RunsTheActivity(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: reviewActivity})
	env.OnActivity(reviewActivity, mock.Anything, Input{TenantID: "t", Name: "disk"}).Return(nil).Once()
	env.ExecuteWorkflow(Workflow, Input{TenantID: "t", Name: "disk"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

// registerMeaning registers stand-ins for the meaning activities and the
// embedder, so the workflow's own branching is what is tested.
func registerMeaning(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: reviewActivity})
	env.RegisterActivityWithOptions(func(context.Context, Input) (MeaningTexts, error) { return MeaningTexts{}, nil }, activity.RegisterOptions{Name: meaningTextsActivity})
	env.RegisterActivityWithOptions(func(context.Context, MeaningInput) (bool, error) { return false, nil }, activity.RegisterOptions{Name: meaningCheckActivity})
	env.RegisterActivityWithOptions(func(context.Context, embedtemporal.EmbedInput) ([][]float32, error) { return nil, nil }, activity.RegisterOptions{Name: embedtemporal.EmbedActivity})
}

// A similar context found by meaning is filed and the LLM is not asked.
func TestWorkflow_MeaningFiledSkipsTheLLM(t *testing.T) {
	env := temporaltest.NewEnv()
	registerMeaning(env)
	in := Input{TenantID: "t", Name: "laptop", Model: "m"}
	texts := MeaningTexts{Names: []string{"laptop"}, Texts: []string{"laptop: notebook"}}
	env.OnActivity(meaningTextsActivity, mock.Anything, in).Return(texts, nil).Once()
	env.OnActivity(embedtemporal.EmbedActivity, mock.Anything, mock.Anything).Return([][]float32{{1, 0}}, nil).Once()
	env.OnActivity(meaningCheckActivity, mock.Anything, mock.Anything).Return(true, nil).Once()
	env.ExecuteWorkflow(Workflow, in)
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
	env.AssertNotCalled(t, reviewActivity, mock.Anything, mock.Anything)
}

// The embedder down: the context stays unchecked and the LLM review runs.
func TestWorkflow_EmbedderDownGoesToTheLLM(t *testing.T) {
	env := temporaltest.NewEnv()
	registerMeaning(env)
	in := Input{TenantID: "t", Name: "laptop", Model: "m"}
	env.OnActivity(meaningTextsActivity, mock.Anything, in).Return(MeaningTexts{Names: []string{"laptop"}, Texts: []string{"x"}}, nil).Once()
	env.OnActivity(embedtemporal.EmbedActivity, mock.Anything, mock.Anything).Return(nil, errors.New("down"))
	env.OnActivity(reviewActivity, mock.Anything, in).Return(nil).Once()
	env.ExecuteWorkflow(Workflow, in)
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

// The sweep keeps paging when work from the first page cannot complete.
func TestSweep_StartsReviewBeyondFirstPage(t *testing.T) {
	env := temporaltest.NewEnv()
	registerMeaning(env)
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, bson.ObjectID) ([]SweepEntry, error) {
		return nil, nil
	}, activity.RegisterOptions{Name: sweepPageActivity})
	page := make([]SweepEntry, sweepBatch)
	for i := range page {
		page[i] = SweepEntry{ID: bson.NewObjectID(), TenantID: "t", Name: fmt.Sprintf("pending-%d", i)}
		env.OnWorkflow(WorkflowName, mock.Anything, Input{TenantID: "t", Name: page[i].Name, Model: "m"}).
			Return(errors.New("review still pending")).Once()
	}
	moved := SweepEntry{ID: bson.NewObjectID(), TenantID: "t", Name: "next"}
	env.OnActivity(sweepPageActivity, mock.Anything, bson.NilObjectID).Return(page, nil).Once()
	env.OnActivity(sweepPageActivity, mock.Anything, page[len(page)-1].ID).Return([]SweepEntry{moved}, nil).Once()
	env.OnWorkflow(WorkflowName, mock.Anything, Input{TenantID: "t", Name: moved.Name, Model: "m"}).Return(nil).Once()
	env.ExecuteWorkflow(Sweep, "m")
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestWorkflow_FallbackGetsCheckedDescription(t *testing.T) {
	env := temporaltest.NewEnv()
	registerMeaning(env)
	in := Input{TenantID: "t", Name: "laptop", Model: "m"}
	texts := MeaningTexts{Names: []string{"laptop"}, Texts: []string{"laptop: notebook"}, Descs: []string{"notebook"}}
	env.OnActivity(meaningTextsActivity, mock.Anything, in).Return(texts, nil).Once()
	env.OnActivity(embedtemporal.EmbedActivity, mock.Anything, mock.Anything).Return([][]float32{{1, 0}}, nil).Once()
	env.OnActivity(meaningCheckActivity, mock.Anything, mock.Anything).Return(false, nil).Once()
	expected := in
	expected.CheckedDescription = "notebook"
	env.OnActivity(reviewActivity, mock.Anything, expected).Return(nil).Once()
	env.ExecuteWorkflow(Workflow, in)
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}
