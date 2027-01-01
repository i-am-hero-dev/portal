package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Vector is the stored embedding of one task. _id is the task id: one vector
// per task, replaced when its text or the model changes.
type Vector struct {
	TaskID    bson.ObjectID `bson:"_id"`
	TenantID  string        `bson:"tenantID"`
	Hash      string        `bson:"hash"`  // TextHash of the embedded text + model
	Model     string        `bson:"model"` // e.g. bge-m3
	Values    []float32     `bson:"values"`
	UpdatedAt time.Time     `bson:"updatedAt"`
}

// Store keeps task vectors in the taskEmbeddings collection.
type Store struct {
	coll *mongo.Collection
}

// NewStore wraps the collection.
func NewStore(coll *mongo.Collection) *Store { return &Store{coll: coll} }

// EnsureIndexes adds the tenant index used by every lookup.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "_id", Value: 1}}}})
	if err != nil {
		return fmt.Errorf("embedding indexes: %w", err)
	}
	return nil
}

// TextHash identifies what was embedded: a changed title, description or
// model gives a new hash, so the vector is stale and gets re-embedded.
func TextHash(model, text string) string {
	sum := sha256.Sum256([]byte(model + "\x00" + text))
	return hex.EncodeToString(sum[:16])
}

// Get returns the stored vectors of these tasks in the caller's tenant,
// keyed by task id hex. Missing tasks are simply absent.
func (s *Store) Get(ctx context.Context, ids []bson.ObjectID) (map[string]Vector, error) {
	out := make(map[string]Vector, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}}))
	if err != nil {
		return nil, fmt.Errorf("find vectors: %w", err)
	}
	var vs []Vector
	if err := cur.All(ctx, &vs); err != nil {
		return nil, fmt.Errorf("decode vectors: %w", err)
	}
	for _, v := range vs {
		out[v.TaskID.Hex()] = v
	}
	return out, nil
}

// Put stores (or replaces) a task's vector in the caller's tenant.
func (s *Store) Put(ctx context.Context, taskID bson.ObjectID, hash, model string, values []float32) error {
	tid := tenant.MustGet(ctx)
	doc := Vector{TaskID: taskID, TenantID: tid, Hash: hash, Model: model, Values: values, UpdatedAt: utc.Now()}
	_, err := s.coll.ReplaceOne(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "tenantID", Value: tid}}, doc, options.Replace().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("put vector: %w", err)
	}
	return nil
}
