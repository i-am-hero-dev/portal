// Package apps — hub_mcp_runs_start.go lets MCP start_run queue an agent run
// the same way the Run button on the task page does (HERO-284).
package apps

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// StartRun queues a run of the task in mode. machine is a runner name or id
// ("" = any machine); like the task page, only the tenant's own, not revoked
// runners that can do the mode are accepted. Who may call this at all is
// decided in mcpserver (owner tokens only).
func (m mcpRuns) StartRun(ctx context.Context, taskID, mode, machine string) (*mcpserver.RunView, error) {
	if mode != model.ModeAuto && mode != model.ModeHandsOn && mode != model.ModeTest {
		return nil, errx.Validation("mode must be auto, hands-on or test")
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
		pin = &rn.ID
	}
	if _, err := m.svc.StartOn(ctx, taskID, mode, pin, ""); err != nil {
		return nil, err
	}
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, errx.NotFound("task not found")
	}
	return m.LatestRun(ctx, id)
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
