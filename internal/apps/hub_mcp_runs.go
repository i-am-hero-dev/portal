// Package apps — hub_mcp_runs.go gives MCP get_task the task's newest agent
// run (HERO-160).
package apps

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
)

// mcpRuns adapts the run service to mcpserver.Runs.
type mcpRuns struct {
	svc      runner.RunService
	machines runner.Service // paired machines, for start_run (HERO-284)
}

func (m mcpRuns) LatestRun(ctx context.Context, taskID bson.ObjectID) (*mcpserver.RunView, error) {
	rs, err := m.svc.ListByTask(ctx, taskID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	r := rs[0]
	v := &mcpserver.RunView{
		State: r.State, Mode: r.Mode, Machine: r.RunnerName, SessionID: r.SessionID,
		Reason: r.Reason, UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339),
	}
	for _, d := range r.Deliveries {
		if d.PRURL != "" {
			v.PRs = append(v.PRs, d.PRURL)
		}
		if d.NeedsPR != "" {
			v.NeedsPR = append(v.NeedsPR, d.Repo+": "+d.NeedsPR)
		}
	}
	return v, nil
}

// gtdWaiting adapts the run service to the review's "To check" block.
// Only runs of tasks the session may see are listed: the run storage knows
// the tenant, not the session's areas, so each task is checked through the
// area-scoped task service (HERO-160 review).
type gtdWaiting struct {
	svc   runner.RunService
	tasks interface {
		GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	}
}

func (g gtdWaiting) Waiting(ctx context.Context) ([]gtdweb.WaitingRun, error) {
	rs, err := g.svc.Waiting(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gtdweb.WaitingRun, 0, len(rs))
	for _, r := range rs {
		if _, terr := g.tasks.GetByID(ctx, r.TaskID.Hex()); terr != nil {
			continue // outside the session's areas (or gone)
		}
		out = append(out, gtdweb.WaitingRun{TaskKey: r.TaskKey, Title: r.Title, Machine: r.RunnerName})
	}
	return out, nil
}
