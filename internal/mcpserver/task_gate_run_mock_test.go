package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
)

// startingRuns is the run service with the parts that start_run finds on it by its type.
type startingRuns struct {
	*mocks.Runs
	*mocks.RunStarter
	*mocks.ExecutorStarter
}

// A run of the orchestrator goes through the same gate: nothing starts on a text that was
// not read, and a look right before the start may still refuse it.
func TestMCP_StartRunThroughTheGate(t *testing.T) {
	for name, c := range map[string]struct {
		first, last error
		want        string
	}{
		"not read":                   {errx.Conflict("nobody has read its text yet"), nil, "nobody has read its text yet"},
		"the text changed meanwhile": {nil, errx.Conflict("they changed after they were read"), "changed after they were read"},
		"read":                       {nil, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateToolRig(t)
			starter := mocks.NewExecutorStarter(t)
			g.cfg.Runs = startingRuns{mocks.NewRuns(t), mocks.NewRunStarter(t), starter}
			orchestrator := &apitokenmodel.Token{
				RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: g.project.Key, ProjectID: g.project.ID.Hex(),
				Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite},
			}
			g.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, orchestrator) }
			g.reader.EXPECT().Check(mock.Anything, mock.Anything, "").Return(taskread.Pass{}, c.first).Once()
			if c.first == nil {
				starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
					return &mcpserver.RunView{}, may(ctx)
				}).Once()
				g.reader.EXPECT().Check(mock.Anything, mock.Anything, "").Return(taskread.Pass{}, c.last).Once()
			}
			if c.want == "" {
				g.reader.EXPECT().HandedOut(mock.Anything, mock.Anything, taskread.Pass{}).Return(nil).Once()
			}
			g.start()
			if c.want != "" {
				assert.Contains(t, g.refused("start_run", map[string]any{"task_key": "WORK-1"}), c.want)
				return
			}
			g.must("start_run", map[string]any{"task_key": "WORK-1"})
		})
	}
}
