// Package storage reads the admin numbers straight from MongoDB collections.
// It takes raw collections on purpose: the numbers span all accounts, so the
// tenant filter helpers must not be used here. Nothing in this package writes.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/model"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/mg"
)

// Mongo is the cross-account read-only storage.
type Mongo struct {
	users, runs, runners, tokens, attachments *mongo.Collection
	// subscriptions, tasks and projects are read per account for the Users
	// panel and the user detail.
	subscriptions, tasks, projects *mongo.Collection
	temporalSamples                *mongo.Collection
}

var _ admin.Storage = (*Mongo)(nil)

// New binds the collections the Summary counts.
func New(s *mg.Session) *Mongo {
	return &Mongo{
		users:           s.Collection("users"),
		temporalSamples: s.Collection("admin_health"),
		runs:            s.Collection("agent_runs"),
		runners:         s.Collection("runners"),
		tokens:          s.Collection("api_tokens"),
		attachments:     s.Collection("attachments"),
		subscriptions:   s.Collection("subscriptions"), tasks: s.Collection("tasks"), projects: s.Collection("projects"),
	}
}

// notDemo leaves out the shared demo account: it is visitors playing, not
// users of the product, and its data is reset every hour.
func notDemo() bson.D {
	return bson.D{{Key: "tenantID", Value: bson.D{{Key: "$ne", Value: demomode.UserID}}}}
}

// and adds conditions to the not-demo filter.
func and(extra ...bson.E) bson.D {
	return append(notDemo(), extra...)
}

// since is "field >= t".
func since(field string, t time.Time) bson.E {
	return bson.E{Key: field, Value: bson.D{{Key: "$gte", Value: t}}}
}

// notSet is "field is absent or null": a live (not deleted, not revoked) row.
func notSet(field string) bson.E { return bson.E{Key: field, Value: nil} }

// Summary counts each collection once. Plain count queries: the page is for
// one owner, so there is no cache and no pre-aggregation to keep in step.
func (m *Mongo) Summary(ctx context.Context, from time.Time) (*model.Summary, error) {
	out := &model.Summary{Since: from}
	counts := []struct {
		name   string
		coll   *mongo.Collection
		filter bson.D
		dst    *int64
	}{
		{"users", m.users, and(notSet("deletedAt")), &out.Users},
		{"new users", m.users, and(notSet("deletedAt"), since("createdAt", from)), &out.NewUsers7d},
		{"active users", m.users, and(notSet("deletedAt"), since("lastSeenAt", from)), &out.Active7d},
		{"agent runs", m.runs, and(since("createdAt", from)), &out.Runs7d},
		{"runners", m.runners, and(notSet("revokedAt")), &out.Runners},
		{"api tokens", m.tokens, and(notSet("revokedAt"), notSet("runID")), &out.Tokens},
		{"attachments", m.attachments, notDemo(), &out.Attachments},
	}
	for _, c := range counts {
		n, err := c.coll.CountDocuments(ctx, c.filter)
		if err != nil {
			return nil, fmt.Errorf("admin summary: count %s: %w", c.name, err)
		}
		*c.dst = n
	}
	return out, nil
}
