package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// TabSeenMongoStorage keeps when the owner last looked at a tab of a task
// page (task_tab_seen: one record per tenant, task and tab), so the tab can
// count what came after it as new. It lives on the server, not in the
// browser, so the count is the same on the phone and the laptop.
type TabSeenMongoStorage struct{ coll *mongo.Collection }

// tabSeenDoc is one record.
type tabSeenDoc struct {
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	Tab      string        `bson:"tab"`
	At       time.Time     `bson:"at"`
}

// NewTabSeenMongoStorage opens the storage on the session's database.
func NewTabSeenMongoStorage(ses *mg.Session) *TabSeenMongoStorage {
	return &TabSeenMongoStorage{coll: ses.Collection("task_tab_seen")}
}

// EnsureIndexes makes the one-record-per-tab index.
func (s *TabSeenMongoStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "tab", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("ensure task tab seen indexes: %w", err)
	}
	return nil
}

// SeenAt returns when the tab was last seen; the zero time when never.
func (s *TabSeenMongoStorage) SeenAt(ctx context.Context, taskID bson.ObjectID, tab string) (time.Time, error) {
	var d tabSeenDoc
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "tab", Value: tab}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("find task tab seen: %w", err)
	}
	return d.At, nil
}

// MarkSeen stores that the tab was seen at the time.
func (s *TabSeenMongoStorage) MarkSeen(ctx context.Context, taskID bson.ObjectID, tab string, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "tab", Value: tab}})
	upd := bson.D{{Key: "$set", Value: tabSeenDoc{TenantID: tenant.Get(ctx), TaskID: taskID, Tab: tab, At: at}}}
	if _, err := s.coll.UpdateOne(ctx, filter, upd, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("mark task tab seen: %w", err)
	}
	return nil
}
