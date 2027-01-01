package refresh

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/pkg/logctx"
)

// Announce wakes the open pages of a project whose release card says something
// new; a lost event only delays a page.
func Announce(pub event.Publisher, log *zap.Logger) func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
	return func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
		e, err := eventmodel.NewEvent(live.ReleaseChangedTopic, tenantID, "release", map[string]string{"projectID": projectID.Hex()})
		if err == nil {
			err = pub.Publish(ctx, e)
		}
		if err != nil {
			logctx.L(ctx, log).Warn("announce release change", zap.String("project_id", projectID.Hex()), zap.Error(err))
		}
	}
}
