package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/logctx"
)

// TaskFacts loads the task once for the runs line of the task page, which
// used to load it again for each fact.
func (s *Runs) TaskFacts(ctx context.Context, taskID bson.ObjectID) (runner.TaskFacts, error) {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return runner.TaskFacts{}, err
	}
	prs := []string{}
	if s.prs != nil {
		branches, perr := s.prs.PRBranches(ctx, taskID)
		if perr != nil {
			logctx.L(ctx, s.cfg.Log).Warn("task PRs for the runs line", zap.Error(perr))
		}
		prs = append(prs, branches...)
	}
	p, perr := tags.RunPipeline(t)
	return runner.TaskFacts{
		ProjectID: t.ProjectID, ForAgent: tags.IsAgentTask(t), PRs: append(prs, linkedPRs(t)...),
		Source: externalSource(t), Check: perr == nil && p == tags.ReadOnlyPipeline, Pipeline: p,
	}, nil
}
