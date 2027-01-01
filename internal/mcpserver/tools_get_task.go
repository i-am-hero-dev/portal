// Package mcpserver — tools_get_task.go answers get_task: one task with everything
// around it. The brief view of it is in tools_brief.go.
package mcpserver

import (
	"cmp"
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func (s *Server) getTask(ctx context.Context, _ *mcp.CallToolRequest, in GetTaskIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, TaskOut{}, err
	}
	if err := checkView(&in); err != nil {
		return nil, TaskOut{}, err
	}
	if in.View == viewBrief {
		out, err := s.briefTask(ctx, in.TaskKey)
		return nil, out, err
	}
	// Validate before loading, so a bad limit is a 422 and not half a reply.
	limit, err := commentsLimit(in.CommentsLimit)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	// Related and Checks list other tasks by title: not for a run token, which may
	// see only its own task.
	tok := tokenhandlers.TokenFromContext(ctx)
	seesOthers := tok == nil || !tok.IsRun()
	var (
		out                    TaskOut
		checksErr, commentsErr error
		ended                  *AssignmentEndView
		endErr                 error
		comments               []*taskmodel.Comment
		id                     = t.ID.Hex() // from the area-scoped load above
	)
	// None of these needs the answer of another, and each sets its own fields.
	together(
		func() {
			one := []TaskView{s.view(ctx, t, idx, true)}
			s.addHolds(ctx, []*taskmodel.Task{t}, one)
			out.Task = one[0]
			out.Estimate = s.taskEstimate(ctx, t, out.Task.Tier, seesOthers)
		},
		func() {
			if seesOthers {
				out.Related = s.related(ctx, t, idx)
			}
		},
		func() {
			if seesOthers {
				out.Checks, checksErr = s.taskChecks(ctx, t)
			}
		},
		func() { out.Run = s.latestRun(ctx, id) },
		func() { out.Spend = s.taskSpend(ctx, id) },
		func() { out.Reactions = s.taskReactions(ctx, id) },
		func() { out.Tests, out.Testing = s.taskTests(ctx, id) },
		func() { out.CI = s.taskCI(ctx, t.ID) },
		func() { comments, commentsErr = s.cfg.Comments.ListByTask(ctx, id) },
		func() { ended, endErr = s.endView(ctx, t) },
	)
	if err = cmp.Or(checksErr, commentsErr, endErr); err != nil {
		return nil, TaskOut{}, err
	}
	out.Task.LastAssignment = ended
	out.Reviews = newestReviews(comments)
	for i := range out.Reviews {
		nameScenarios(t, out.Reviews[i].Points)
	}
	out.Spend.priceReviews(out.Reviews)
	asked, err := in.pick(comments)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if in.Comments {
		out.Comments = newestComments(asked, limit)
		out.CommentsOlder = len(asked) - len(out.Comments)
		for i := range out.Comments {
			if r := out.Comments[i].Review; r != nil {
				nameScenarios(t, r.Points)
			}
		}
	}
	return nil, out, nil
}

// taskOut loads a task by key and returns its detailed view.
func (s *Server) taskOut(ctx context.Context, key string) (*mcp.CallToolResult, TaskOut, error) {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	return nil, TaskOut{Task: s.view(ctx, t, idx, true)}, nil
}
