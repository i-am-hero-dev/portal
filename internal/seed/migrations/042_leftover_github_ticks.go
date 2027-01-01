package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// LeftoverGitHubTicks removes the members' ticks for repos that are not in the
// project any more. A repo takes its ticks along since; one removed before that
// left them, unseen in the form. A re-run finds none.
func LeftoverGitHubTicks(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     42,
		Description: "remove the GitHub ticks of repos that left their project",
		Up: func(ctx context.Context) error {
			cur, err := session.Collection("run_defaults").Find(ctx, bson.D{})
			if err != nil {
				return fmt.Errorf("read run defaults: %w", err)
			}
			var rows []model.RunDefault
			if err = cur.All(ctx, &rows); err != nil {
				return fmt.Errorf("decode run defaults: %w", err)
			}
			defaults := service.NewRunDefaults(storage.NewDefaultStorage(session), nil, nil, nil)
			removed := 0
			for i := range rows {
				r := &rows[i]
				ticked := map[string]bool{}
				for _, repo := range r.LendRepos {
					ticked[repo] = true
				}
				for _, own := range r.Members {
					for _, repo := range own.LendRepos {
						ticked[repo] = true
					}
				}
				for repo := range ticked {
					remote := "github.com/" + repo
					n, err := session.Collection("agent_routes").CountDocuments(ctx, bson.D{
						{Key: "tenantID", Value: r.TenantID},
						{Key: "projectID", Value: r.ProjectID},
						{Key: "kind", Value: "git_remote"},
						{Key: "pattern", Value: remote},
						{Key: "status", Value: bson.D{{Key: "$ne", Value: "pending"}}},
					})
					if err != nil {
						return fmt.Errorf("find repo of a tick: %w", err)
					}
					if n > 0 {
						continue
					}
					if err = defaults.RepoLeaves(tenant.Set(ctx, r.TenantID), r.ProjectID, remote); err != nil {
						return fmt.Errorf("remove a leftover tick: %w", err)
					}
					removed++
				}
			}
			log.Info("leftover github ticks migration done", zap.Int("repos", removed))
			return nil
		},
	}
}
