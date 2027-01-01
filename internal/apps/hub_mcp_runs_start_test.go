package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// start_run with a pipeline: only for an auto run, and only on a machine that
// has it. Without one the run starts as from the Run button.
func TestMCPStartRun_Pipeline(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), Name: "studio"}
	rn.Status.Pipelines = []string{"auto@v1", model.CodexPipeline}
	task := bson.NewObjectID()
	svc, machines := runnermocks.NewRunService(t), runnermocks.NewService(t)
	machines.EXPECT().List(mock.Anything).Return([]*model.Runner{rn}, nil)
	svc.EXPECT().ListByTask(mock.Anything, task).Return(nil, nil)
	var pipelines []string // of StartPipeline
	plain := 0             // calls of StartOn
	svc.EXPECT().StartPipeline(mock.Anything, task.Hex(), mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ string, _ *bson.ObjectID, pipeline string) (*model.Run, error) {
			pipelines = append(pipelines, pipeline)
			return &model.Run{}, nil
		})
	svc.EXPECT().StartOn(mock.Anything, task.Hex(), "auto", &rn.ID, "", model.DangerChoice{}).
		RunAndReturn(func(context.Context, string, string, *bson.ObjectID, string, model.DangerChoice) (*model.Run, error) {
			plain++
			return &model.Run{}, nil
		})
	m := mcpRuns{svc: svc, machines: machines}
	start := func(mode, machine, pipeline string) error {
		_, err := m.StartRun(context.Background(), task.Hex(), mode, machine, pipeline)
		return err
	}
	require.Equal(t, 422, errx.HTTPStatus(start("hands-on", "studio", model.CodexPipeline)))
	require.Equal(t, 422, errx.HTTPStatus(start("auto", "studio", "review@v1")))
	require.Empty(t, pipelines)

	require.NoError(t, start("auto", "studio", model.CodexPipeline))
	require.NoError(t, start("auto", "", "review@v1"))
	require.Equal(t, []string{model.CodexPipeline, "review@v1"}, pipelines)
	require.Zero(t, plain)

	require.NoError(t, start("auto", "studio", ""))
	require.Equal(t, 1, plain)
}
