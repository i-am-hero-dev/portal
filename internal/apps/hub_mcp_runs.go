// Package apps — hub_mcp_runs.go gives MCP get_task the task's newest agent
// run (HERO-160).
package apps

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/mcpserver"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/runner"
	runnersvc "iamhero.dev/internal/runner/service"
	taskpkg "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// mcpRuns adapts the run service to mcpserver.Runs.
type mcpRuns struct {
	svc      runner.RunService
	machines runner.Service // paired machines, for start_run
	commands *runnersvc.SessionCommands
	// orchestrator starts runs for the orchestrator of a project; nil = never.
	orchestrator *orchsvc.Service
}

// RetrySession continues the task's newest run after it lost its agent.
func (m mcpRuns) RetrySession(ctx context.Context, taskID bson.ObjectID) (*mcpserver.RunView, error) {
	rs, err := m.svc.ListByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 || m.commands == nil {
		return nil, errx.Conflict("This task has no session to retry.")
	}
	if err = m.commands.RetryByToken(ctx, rs[0].ID); err != nil {
		return nil, err
	}
	return m.LatestRun(ctx, taskID)
}

// LimitWaits implements mcpserver.LimitWaits.
func (m mcpRuns) LimitWaits(ctx context.Context) ([]mcpserver.LimitWaitView, error) {
	rs, err := m.svc.LimitWaits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]mcpserver.LimitWaitView, len(rs))
	for i, r := range rs {
		out[i] = mcpserver.LimitWaitView{TaskKey: r.TaskKey, SessionID: r.SessionID, Machine: r.RunnerName, State: r.LimitLabel()}
	}
	return out, nil
}

func (m mcpRuns) LatestRun(ctx context.Context, taskID bson.ObjectID) (*mcpserver.RunView, error) {
	rs, err := m.svc.ListByTask(ctx, taskID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	r := rs[0]
	v := &mcpserver.RunView{
		State: r.State, Mode: r.Mode, Machine: r.RunnerName, SessionID: r.SessionID,
		Reason: r.Reason, UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339), Waits: r.LimitLabel(),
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
	var visible map[bson.ObjectID]bool
	if v, ok := g.tasks.(taskpkg.VisibleIDs); ok && len(rs) > 0 {
		ids := make([]bson.ObjectID, 0, len(rs))
		for _, r := range rs {
			ids = append(ids, r.TaskID)
		}
		if visible, err = v.VisibleIDs(ctx, ids); err != nil {
			return nil, err
		}
	}
	for _, r := range rs {
		if visible != nil {
			if visible[r.TaskID] {
				out = append(out, gtdweb.WaitingRun{TaskKey: r.TaskKey, Title: r.Title, Machine: r.RunnerName})
			}
			continue
		}
		if _, terr := g.tasks.GetByID(ctx, r.TaskID.Hex()); terr != nil {
			continue // outside the session's areas (or gone)
		}
		out = append(out, gtdweb.WaitingRun{TaskKey: r.TaskKey, Title: r.Title, Machine: r.RunnerName})
	}
	return out, nil
}
