package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/mg"
)

// SessionRoles says what the orchestrator of each project uses its open sessions
// for: one session may get tasks in a project and review in another. Only
// orchestrators that are on count; a paused one keeps its sessions.
func (s *Mongo) SessionRoles(ctx context.Context) (event.Roles, error) {
	cur, err := s.settings.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "on", Value: true}}),
		options.Find().SetProjection(bson.D{{Key: fieldProject, Value: 1}, {Key: "sessions", Value: 1}, {Key: "reviewers", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find sessions of orchestrators: %w", err)
	}
	var all []model.Settings
	if err := cur.All(ctx, &all); err != nil {
		return nil, fmt.Errorf("decode sessions of orchestrators: %w", err)
	}
	roles := event.Roles{}
	for i := range all {
		for _, id := range all[i].Reviewers {
			roles[id] = append(roles[id], event.ProjectRole{ProjectID: all[i].ProjectID, Role: event.RoleReviews})
		}
		for _, id := range all[i].Sessions {
			roles[id] = append(roles[id], event.ProjectRole{ProjectID: all[i].ProjectID, Role: event.RoleTasks})
		}
	}
	return roles, nil
}
