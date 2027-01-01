package delivery

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// DeployedRepos tells which of repos came to production at least once.
type DeployedRepos interface {
	DeployedRepos(ctx context.Context, projectID bson.ObjectID, repos []string) ([]string, error)
}

// ToDeploy are the merged pull requests of the task that a deploy is waited for, see
// model.Delivery.ToDeploy. Everybody who closes a merged task asks this one question.
func ToDeploy(ctx context.Context, s DeployedRepos, d *model.Delivery) ([]*model.PR, error) {
	repos := d.NotLiveRepos()
	if len(repos) == 0 {
		return nil, nil
	}
	deployed, err := s.DeployedRepos(ctx, d.ProjectID, repos)
	if err != nil {
		return nil, err
	}
	return d.ToDeploy(deployed), nil
}

// Settled: every pull request of the task is merged or closed, and no deploy is waited for.
func Settled(ctx context.Context, s DeployedRepos, d *model.Delivery) (bool, error) {
	if _, all := d.AllMerged(); !all {
		return false, nil
	}
	left, err := ToDeploy(ctx, s, d)
	return err == nil && len(left) == 0, err
}
