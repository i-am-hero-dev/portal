package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

const opExists = "$exists"

// ProjectSessions fills agent_project_sessions from the events routed to a
// project so far. New events are counted as they arrive. It counts from the
// events, so a re-run gives the same rows.
func ProjectSessions(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     40,
		Description: "sum the routed agent events by project and session",
		Up: func(ctx context.Context) error {
			routed := bson.D{{Key: "projectID", Value: bson.D{{Key: opExists, Value: true}}}}
			if err := storage.NewMongoStorage(session).RecountProjectSessions(ctx, routed); err != nil {
				return fmt.Errorf("fill project sessions: %w", err)
			}
			log.Info("project sessions migration done")
			return nil
		},
	}
}
