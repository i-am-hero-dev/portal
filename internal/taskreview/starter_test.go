package taskreview

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// A task with no pending mark starts nothing; a pending one starts the review
// of its run.
func TestStarter_StartsOnlyAPendingReview(t *testing.T) {
	w := newWorld()
	tc := &mocks.Client{}
	tc.On("ExecuteWorkflow", mock.Anything, mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
		return o.ID == "taskreview-"+w.t.ID.Hex()+"-g1"
	}), WorkflowName, w.input()).Return(nil, nil).Once()
	s := NewStarter(tc, "q", w, zap.NewNop())
	ctx := tenant.Set(context.Background(), "t1")

	require.NoError(t, s.OnCreate(ctx, &taskmodel.Task{}))
	require.NoError(t, s.OnCreate(ctx, &taskmodel.Task{PRDReview: &taskmodel.PRDReview{State: taskmodel.PRDReviewSkipped}}))
	require.NoError(t, s.OnCreate(ctx, w.t))
	tc.AssertExpectations(t)
}

// A workflow that cannot be started releases the task at once instead of
// leaving it locked until the deadline.
func TestStarter_StartFailureReleasesTheTask(t *testing.T) {
	w := newWorld()
	tc := &mocks.Client{}
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, mock.Anything).Return(nil, errors.New("temporal down"))
	s := NewStarter(tc, "q", w, zap.NewNop())

	err := s.OnCreate(tenant.Set(context.Background(), "t1"), w.t)
	require.Error(t, err)
	assert.Equal(t, taskmodel.PRDReviewUnavailable, w.t.PRDReview.State)
	assert.False(t, w.t.PRDReview.Awaiting(w.t.PRDReview.At))
}
