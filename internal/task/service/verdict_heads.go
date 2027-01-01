package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// PullHeads are the heads of the open pull requests of t, as model.HeadKey.
func (s *TaskService) PullHeads(ctx context.Context, t *model.Task) ([]string, error) {
	if s.pulls == nil {
		return nil, nil
	}
	open, err := s.pulls.OpenPulls(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		logctx.L(ctx, s.log).Warn("read the pull requests for a verdict", zap.String("task", t.Key), zap.Error(err))
		return nil, fmt.Errorf("read the pull request heads of %s: %w", t.Key, err)
	}
	var heads []string
	for _, p := range open[t.ID] {
		if p.Head != "" {
			heads = append(heads, model.HeadKey(p.Repo, p.Head))
		}
	}
	return heads, nil
}

// headsSeen are the heads that the owner's page showed. It refuses a page that showed others
// than there are now. A push after this read is not covered: the verdict names its commits.
func (s *TaskService) headsSeen(ctx context.Context, t *model.Task, seen string) ([]string, error) {
	now, err := s.PullHeads(ctx, t)
	if err != nil {
		return nil, err
	}
	if model.HeadsText(now) != seen {
		return nil, task.ErrHeadsOutdated
	}
	return strings.Fields(seen), nil
}
