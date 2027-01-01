package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runmocks "iamhero.dev/internal/runner/mocks"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// TestRuns_ResumeAndTakeOver_CheckTaskScopeFirst: a caller that cannot see the
// task must get the task's refusal, never touch or probe its runs.
func TestRuns_ResumeAndTakeOver_CheckTaskScopeFirst(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, nil, fixedDefault{})
	// The task service refuses a task outside the caller's areas. The run storage mock
	// expects no call: a look at the run before the task scope check fails the test.
	hidden := svcmocks.NewTasks(t)
	hidden.EXPECT().GetByID(mock.Anything, task.ID.Hex()).Return(nil, errx.NotFound("task not found"))
	s.cfg.Tasks = hidden
	s.cfg.Runs = runmocks.NewRunStorage(t)
	runID := bson.NewObjectID().Hex()

	_, err := s.Resume(ctx, task.ID.Hex(), runID, true)
	require.Equal(t, 404, errx.HTTPStatus(err))
	_, err = s.TakeOver(actor.WithPerson(ctx, "alice"), task.ID.Hex(), runID, "", "")
	require.Equal(t, 404, errx.HTTPStatus(err))
}
