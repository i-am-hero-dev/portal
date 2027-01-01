package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// projectRepo is the project's repo ("" = none). Inside a page render
// (tasktier.WithRenderMemo) it is looked up once per project: the
// page's tier lookups each need it, and each lookup is two queries.
func (s *Service) projectRepo(ctx context.Context, projectID bson.ObjectID) (string, error) {
	memo := tasktier.RenderMemoOf(ctx)
	if r, ok := memo.Repo(projectID); ok {
		return r, nil
	}
	r, err := s.repos.ProjectRepo(ctx, projectID)
	if err != nil {
		return "", err
	}
	memo.SetRepo(projectID, r)
	return r, nil
}
