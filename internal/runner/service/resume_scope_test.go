package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// hiddenTask is a task lookup that refuses, as the task service does for a
// task outside the caller's areas.
type hiddenTask struct{}

func (hiddenTask) GetByID(context.Context, string) (*taskmodel.Task, error) {
	return nil, errx.NotFound("task not found")
}

// runGetFails marks any look at the run: it must not happen before the task
// scope check.
type runGetFails struct {
	createOnlyStore
	t *testing.T
}

func (g *runGetFails) Get(context.Context, string, bson.ObjectID) (*model.Run, error) {
	g.t.Error("Runs.Get was called before the task scope check (HERO-349)")
	return nil, errx.NotFound("run")
}

// TestRuns_ResumeAndTakeOver_CheckTaskScopeFirst: a caller that cannot see the
// task must get the task's refusal, never touch or probe its runs (HERO-349).
func TestRuns_ResumeAndTakeOver_CheckTaskScopeFirst(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, nil, fixedDefault{})
	s.cfg.Tasks = hiddenTask{}
	s.cfg.Runs = &runGetFails{t: t}
	runID := bson.NewObjectID().Hex()

	_, err := s.Resume(ctx, task.ID.Hex(), runID)
	require.Equal(t, 404, errx.HTTPStatus(err))
	_, err = s.TakeOver(ctx, task.ID.Hex(), runID, "", "")
	require.Equal(t, 404, errx.HTTPStatus(err))
}
