package repofile

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Store keeps the files of tasks in "repoFiles" and their bytes in
// "repoFileBlobs", where a tenant has one document per content. A blob lists
// the links that use it: adding a link to it and deleting it when the list is
// empty are each one atomic write of that document, so a blob in use never goes.
type Store struct {
	files *mongo.Collection
	blobs *mongo.Collection
}

// NewStore returns the storage.
func NewStore(s *mg.Session) *Store {
	return &Store{files: s.Collection("repoFiles"), blobs: s.Collection("repoFileBlobs")}
}

// use is one link that shows a blob.
type use struct {
	Task bson.ObjectID `bson:"task"`
	Link string        `bson:"link"`
}

// EnsureIndexes creates the indexes. StorageUsed reads size from its index, so
// no bytes are loaded to count them.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.files, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "link", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("repo file indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.blobs, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "sha", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "uses.task", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "size", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("repo file blob indexes: %w", err)
	}
	return nil
}

// errNoTenant: the waiter calls the storage too, so a tenant that is missing is
// an error, never a panic, and never a filter that matches everybody's files.
var errNoTenant = errors.New("repo files: no tenant in the context")

// owned limits a filter to the tenant of ctx.
func owned(ctx context.Context, filter ...bson.E) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errNoTenant
	}
	return mg.WithTenant(ctx, filter), nil
}

// ofTask limits a filter to one task of the tenant.
func ofTask(ctx context.Context, taskID bson.ObjectID, more ...bson.E) (bson.D, error) {
	return owned(ctx, append(bson.D{{Key: "taskID", Value: taskID}}, more...)...)
}

// List returns the files of a task that were read, or could not be.
func (s *Store) List(ctx context.Context, taskID bson.ObjectID) ([]*File, error) {
	mine, err := ofTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	cur, err := s.files.Find(ctx, mine, options.Find().SetProjection(bson.D{{Key: "html", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("list repo files: %w", err)
	}
	var out []*File
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode repo files: %w", err)
	}
	return out, nil
}

// Find returns one file of a task by id.
func (s *Store) Find(ctx context.Context, taskID, id bson.ObjectID) (*File, error) {
	mine, err := ofTask(ctx, taskID, bson.E{Key: "_id", Value: id})
	if err != nil {
		return nil, err
	}
	var f File
	err = s.files.FindOne(ctx, mine).Decode(&f)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find repo file: %w", err)
	}
	return &f, nil
}

// Save stores the answer for a link, and first the bytes when there are any.
// Repeating it changes nothing.
func (s *Store) Save(ctx context.Context, f *File, data []byte) error {
	mine, err := ofTask(ctx, f.TaskID, bson.E{Key: "link", Value: f.Link})
	if err != nil {
		return err
	}
	if f.Ready() {
		_, err = s.blobs.UpdateOne(ctx,
			mg.WithTenant(ctx, bson.D{{Key: "sha", Value: f.Blob}}),
			bson.D{
				{Key: "$setOnInsert", Value: bson.D{{Key: "size", Value: len(data)}, {Key: "data", Value: data}}},
				{Key: "$addToSet", Value: bson.D{{Key: "uses", Value: use{Task: f.TaskID, Link: f.Link}}}},
			}, options.UpdateOne().SetUpsert(true))
		if err != nil {
			return fmt.Errorf("store the bytes of a repo file: %w", err)
		}
	}
	row := *f
	row.ID, row.TenantID = bson.ObjectID{}, tenant.Get(ctx)
	if _, err = s.files.ReplaceOne(ctx, mine, row, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("store repo file: %w", err)
	}
	return nil
}

// Note stores why a link has no copy, unless there is an answer already.
func (s *Store) Note(ctx context.Context, f *File) error {
	mine, err := ofTask(ctx, f.TaskID, bson.E{Key: "link", Value: f.Link})
	if err != nil {
		return err
	}
	row := *f
	row.ID, row.TenantID = bson.ObjectID{}, tenant.Get(ctx)
	if _, err = s.files.UpdateOne(ctx, mine, bson.D{{Key: "$setOnInsert", Value: row}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("note a repo file that is not read: %w", err)
	}
	return nil
}

// TaskIDs lists the tasks of the tenant that have stored files.
func (s *Store) TaskIDs(ctx context.Context) ([]bson.ObjectID, error) {
	mine, err := owned(ctx)
	if err != nil {
		return nil, err
	}
	var ids []bson.ObjectID
	if err := s.files.Distinct(ctx, "taskID", mine).Decode(&ids); err != nil {
		return nil, fmt.Errorf("list tasks with repo files: %w", err)
	}
	return ids, nil
}

// Has reports whether the tenant already stores this content.
func (s *Store) Has(ctx context.Context, sha string) (bool, error) {
	mine, err := owned(ctx, bson.E{Key: "sha", Value: sha})
	if err != nil {
		return false, err
	}
	n, err := s.blobs.CountDocuments(ctx, mine, options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("look for a stored repo file: %w", err)
	}
	return n > 0, nil
}

// Bytes returns the stored content.
func (s *Store) Bytes(ctx context.Context, sha string) ([]byte, error) {
	mine, err := owned(ctx, bson.E{Key: "sha", Value: sha})
	if err != nil {
		return nil, err
	}
	var b struct {
		Data []byte `bson:"data"`
	}
	err = s.blobs.FindOne(ctx, mine, options.FindOne().SetProjection(bson.D{{Key: "data", Value: 1}})).Decode(&b)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read a stored repo file: %w", err)
	}
	return b.Data, nil
}

// StorageUsed sums the stored bytes of these tenants, for the plan's cap.
func (s *Store) StorageUsed(ctx context.Context, tenantIDs []string) (int64, error) {
	cur, err := s.blobs.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "bytes", Value: bson.D{{Key: "$sum", Value: "$size"}}}}}},
	})
	if err != nil {
		return 0, fmt.Errorf("sum repo file sizes: %w", err)
	}
	var out []struct {
		Bytes int64 `bson:"bytes"`
	}
	if err := cur.All(ctx, &out); err != nil {
		return 0, fmt.Errorf("decode repo file sizes: %w", err)
	}
	if len(out) == 0 {
		return 0, nil
	}
	return out[0].Bytes, nil
}
