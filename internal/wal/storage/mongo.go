// Package storage keeps WAL entries in MongoDB (wal_entries).
package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

var _ wal.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of WAL entries.
type Mongo struct {
	coll *mongo.Collection
}

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo {
	return &Mongo{coll: ses.Collection("wal_entries")}
}

// EnsureIndexes: a project's feed newest first (_id breaks ties for entries
// of the same millisecond, so paging never skips or repeats), the entries of
// a task, and the import key, unique where an entry has one.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectKey", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectKey", Value: 1}, {Key: "taskKeys", Value: 1}, {Key: "createdAt", Value: -1}}},
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectKey", Value: 1}, {Key: "importKey", Value: 1}},
			Options: options.Index().SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "importKey", Value: bson.D{{Key: "$type", Value: "string"}}}}),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure wal indexes: %w", err)
	}
	return nil
}

// Insert stores an entry; a repeated ImportKey is skipped, not an error.
func (s *Mongo) Insert(ctx context.Context, e *model.Entry) (bool, error) {
	if _, err := s.coll.InsertOne(ctx, e); err != nil {
		if e.ImportKey != "" && mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		return false, fmt.Errorf("insert wal entry: %w", err)
	}
	return true, nil
}

// ByKey implements wal.Storage.
func (s *Mongo) ByKey(ctx context.Context, project, importKey string) (*model.Entry, error) {
	var e model.Entry
	if err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectKey", Value: project}, {Key: "importKey", Value: importKey}})).Decode(&e); err != nil {
		return nil, fmt.Errorf("get the stored wal entry of a key: %w", err)
	}
	return &e, nil
}

// Find returns the matching entries, newest first.
func (s *Mongo) Find(ctx context.Context, f *wal.Filter) ([]model.Entry, error) {
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(f.Limit))
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, filterDoc(f)), opts)
	if err != nil {
		return nil, fmt.Errorf("find wal entries: %w", err)
	}
	out := []model.Entry{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode wal entries: %w", err)
	}
	return out, nil
}

// filterDoc builds the query. The search text is matched literally (quoted),
// never as a pattern, so a caller cannot send a costly or invalid regexp.
func filterDoc(f *wal.Filter) bson.D {
	q := bson.D{{Key: "projectKey", Value: f.ProjectKey}}
	if f.TaskKey != "" {
		q = append(q, bson.E{Key: "taskKeys", Value: f.TaskKey})
	}
	if f.Kind != "" {
		q = append(q, bson.E{Key: "kind", Value: f.Kind})
	}
	if f.Session != "" {
		q = append(q, bson.E{Key: "session", Value: f.Session})
	}
	if !f.Since.IsZero() {
		q = append(q, bson.E{Key: "createdAt", Value: bson.D{{Key: "$gt", Value: f.Since}}})
	}
	var and bson.A
	if !f.BeforeID.IsZero() {
		// Newest first by (createdAt, _id): the page after an entry holds what
		// is older, or the same time with a smaller id.
		and = append(and, bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: "createdAt", Value: bson.D{{Key: "$lt", Value: f.BeforeAt}}}},
			bson.D{{Key: "createdAt", Value: f.BeforeAt}, {Key: "_id", Value: bson.D{{Key: "$lt", Value: f.BeforeID}}}},
		}}})
	}
	if f.Query != "" {
		re := bson.D{{Key: "$regex", Value: regexp.QuoteMeta(f.Query)}, {Key: "$options", Value: "i"}}
		and = append(and, bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: "title", Value: re}}, bson.D{{Key: "body", Value: re}},
		}}})
	}
	if len(and) > 0 {
		q = append(q, bson.E{Key: "$and", Value: and})
	}
	return q
}

// Get loads one entry of a project (errx.NotFound when missing).
func (s *Mongo) Get(ctx context.Context, project string, id bson.ObjectID) (*model.Entry, error) {
	var e model.Entry
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectKey", Value: project}, {Key: "_id", Value: id}})).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("wal entry not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get wal entry: %w", err)
	}
	return &e, nil
}
