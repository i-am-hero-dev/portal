// Package apps — hub_mcp_runs_start.go lets MCP start_run queue an agent run
// the same way the Run button on the task page does (HERO-284).
package apps

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// StartRun queues a run of the task in mode. machine is a runner name or id
// ("" = any machine); like the task page, only the tenant's own, not revoked
// runners that can do the mode are accepted. Who may call this at all is
// decided in mcpserver (owner tokens only). pipeline picks how an auto run
// works; "" leaves it to the task's tag and the project's default.
func (m mcpRuns) StartRun(ctx context.Context, taskID, mode, machine, pipeline string) (*mcpserver.RunView, error) {
	if mode != model.ModeAuto && mode != model.ModeHandsOn && mode != model.ModeTest {
		return nil, errx.Validation("mode must be auto, hands-on or test")
	}
	if pipeline != "" && mode != model.ModeAuto {
		return nil, errx.Validation("pipeline goes with mode auto only")
	}
	var pin *bson.ObjectID
	if machine != "" {
		rn, err := m.ownMachine(ctx, machine)
		if err != nil {
			return nil, err
		}
		if !rn.CanDo(mode) {
			return nil, errx.Validation("machine " + rn.Name + " cannot do " + mode + " runs (it reports: " + strings.Join(rn.Status.Modes, ", ") + ")")
		}
		if pipeline != "" && !rn.HasPipeline(pipeline) {
			return nil, errx.Validation("machine " + rn.Name + " has no pipeline " + pipeline + " (it reports: " + strings.Join(model.RunnerPipelines(rn), ", ") + ")")
		}
		pin = &rn.ID
	}
	var err error
	if pipeline != "" {
		_, err = m.svc.StartPipeline(ctx, taskID, pin, pipeline)
	} else {
		_, err = m.svc.StartOn(ctx, taskID, mode, pin, "", model.DangerChoice{})
	}
	if err != nil {
		return nil, err
	}
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, errx.NotFound("task not found")
	}
	return m.LatestRun(ctx, id)
}

// StartExecutor implements mcpserver.ExecutorStarter.
func (m mcpRuns) StartExecutor(ctx context.Context, t *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
	if m.orchestrator == nil {
		return nil, errx.Conflict("this server does not start runs for an orchestrator")
	}
	if _, err := m.orchestrator.StartExecutor(ctx, t, may); err != nil {
		return nil, err
	}
	return m.LatestRun(ctx, t.ID)
}

// ownMachine finds a paired, not revoked runner by name or id.
func (m mcpRuns) ownMachine(ctx context.Context, machine string) (*model.Runner, error) {
	if m.machines == nil {
		return nil, errx.Validation("machines are not available on this server")
	}
	rs, err := m.machines.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.RevokedAt == nil && (r.ID.Hex() == machine || strings.EqualFold(r.Name, machine)) {
			return r, nil
		}
	}
	return nil, errx.Validation("machine " + machine + " is not one of your paired runners")
}
