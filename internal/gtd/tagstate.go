// Package gtd — tagstate.go stores which tags are on hold. Tags themselves
// live on tasks as plain keys; only the "on hold" state needs a document.
// A task carrying an on-hold tag (or a tag nested under one) is not a next
// action — OmniFocus's way to park a context ("office" while on vacation).
package gtd

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// TagHoldStorage persists the set of on-hold tag keys per tenant.
type TagHoldStorage interface {
	// SetHold puts a tag on hold (true) or makes it active again (false).
	SetHold(ctx context.Context, key string, hold bool) error
	// OnHold returns the tenant's on-hold tag keys.
	OnHold(ctx context.Context) ([]string, error)
	EnsureIndexes(ctx context.Context) error
}

// tagHoldDoc is one on-hold tag. Making a tag active deletes its document,
// so the collection only ever holds paused tags.
type tagHoldDoc struct {
	TenantID string    `bson:"tenantID"`
	Key      string    `bson:"key"`
	HeldAt   time.Time `bson:"heldAt"`
}

// TagHoldMongoStorage implements TagHoldStorage on "tagHolds".
type TagHoldMongoStorage struct{ coll *mongo.Collection }

var _ TagHoldStorage = (*TagHoldMongoStorage)(nil)

// NewTagHoldMongoStorage creates the storage.
func NewTagHoldMongoStorage(session *mg.Session) *TagHoldMongoStorage {
	return &TagHoldMongoStorage{coll: session.Collection("tagHolds")}
}

// SetHold upserts or deletes the hold document; both are idempotent.
func (s *TagHoldMongoStorage) SetHold(ctx context.Context, key string, hold bool) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "key", Value: key}})
	if !hold {
		if _, err := s.coll.DeleteOne(ctx, filter); err != nil {
			return fmt.Errorf("delete tag hold: %w", err)
		}
		return nil
	}
	doc := tagHoldDoc{TenantID: tenant.MustGet(ctx), Key: key, HeldAt: utc.Now()}
	_, err := s.coll.ReplaceOne(ctx, filter, doc, options.Replace().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("upsert tag hold: %w", err)
	}
	return nil
}

// OnHold lists the tenant's on-hold keys.
func (s *TagHoldMongoStorage) OnHold(ctx context.Context) ([]string, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}))
	if err != nil {
		return nil, fmt.Errorf("find tag holds: %w", err)
	}
	var docs []tagHoldDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode tag holds: %w", err)
	}
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.Key)
	}
	return out, nil
}

// EnsureIndexes makes (tenantID, key) unique so a tag is held at most once.
func (s *TagHoldMongoStorage) EnsureIndexes(ctx context.Context) error {
	idx := mongo.IndexModel{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "key", Value: 1}},
		Options: options.Index().SetUnique(true),
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{idx}); err != nil {
		return fmt.Errorf("ensure tag hold indexes: %w", err)
	}
	return nil
}

// SetTagHold validates the key and stores the hold state.
func (s *Service) SetTagHold(ctx context.Context, key string, hold bool) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	tag, err := taskmodel.NewTagPair(key, "")
	if err != nil {
		return err
	}
	return s.holds.SetHold(ctx, tag.Key, hold)
}

// tagOnHold reports whether key or any of its ancestors is on hold.
func (idx *Index) tagOnHold(key string) bool {
	for _, k := range taskmodel.TagLineage(key) {
		if idx.onHold[k] {
			return true
		}
	}
	return false
}

// hasHeldTag reports whether any of the task's plain tags is on hold. A
// key:value tag is metadata, not a context: a hold never applies to it, or
// pausing "repo" would hide every repo:* task (HERO-318).
func (idx *Index) hasHeldTag(t *taskmodel.Task) bool {
	for _, tg := range t.Tags {
		if tg.Value == "" && idx.tagOnHold(tg.Key) {
			return true
		}
	}
	return false
}

// WithOnHold records the on-hold tag keys for this evaluation.
func (idx *Index) WithOnHold(keys []string) *Index {
	idx.onHold = make(map[string]bool, len(keys))
	for _, k := range keys {
		idx.onHold[k] = true
	}
	return idx
}

// WithViewer names the person the views are for. Without one (an API token,
// a worker) nothing counts as someone else's.
func (idx *Index) WithViewer(userID string) *Index {
	idx.viewer = userID
	return idx
}

// assignedToOther reports whether t is assigned to a member other than the
// viewer. Such a task is that member's next action, not the viewer's, so the
// available view leaves it out; it stays in every other view (all, overdue,
// a project page), because the viewer may still need to see it. An
// unassigned task belongs to nobody in particular and stays available.
func (idx *Index) assignedToOther(t *taskmodel.Task) bool {
	return idx.viewer != "" && t.AssigneeID != nil && *t.AssigneeID != "" && *t.AssigneeID != idx.viewer
}

// HasAssignees reports whether any task of the working set has an assignee.
func (idx *Index) HasAssignees() bool {
	for _, t := range idx.byID {
		if t.AssigneeID != nil && *t.AssigneeID != "" {
			return true
		}
	}
	return false
}
