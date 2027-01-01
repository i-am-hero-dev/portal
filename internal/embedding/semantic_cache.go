package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// semanticTTL is how long a meaning ranking of a query is reused. Tasks
// change meanwhile; an hour-old ranking is still a good second list next
// to the live keyword hits, and a repeated query costs no embedding.
const semanticTTL = time.Hour

// SemanticResult is one stored meaning ranking: the tasks closest to a
// query, best first, as the background workflow ranked them.
type SemanticResult struct {
	Key      string          `bson:"_id"`
	TenantID string          `bson:"tenantID"`
	TaskIDs  []bson.ObjectID `bson:"taskIDs"`
	At       time.Time       `bson:"at"`
	ExpireAt time.Time       `bson:"expireAt"`
}

// SemanticCache stores meaning rankings by query (collection searchSemantic).
type SemanticCache struct{ coll *mongo.Collection }

// NewSemanticCache wraps the collection.
func NewSemanticCache(coll *mongo.Collection) *SemanticCache { return &SemanticCache{coll: coll} }

// EnsureIndexes adds the TTL index that drops old rankings.
func (c *SemanticCache) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, c.coll, []mongo.IndexModel{{
		Keys: bson.D{{Key: "expireAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0),
	}})
	if err != nil {
		return fmt.Errorf("semantic cache indexes: %w", err)
	}
	return nil
}

// SemanticKey names the ranking of q for a tenant and model: 24 hex
// characters, the shape the page accepts in a live event name. Case and
// spacing do not change the query.
func SemanticKey(tenantID, model, q string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(q)), " ")
	sum := sha256.Sum256([]byte(tenantID + "\x00" + model + "\x00" + norm))
	return hex.EncodeToString(sum[:12])
}

// Get returns the stored ranking under key for the tenant; false when there
// is none (never made, or expired).
func (c *SemanticCache) Get(ctx context.Context, tenantID, key string) ([]bson.ObjectID, bool, error) {
	var r SemanticResult
	err := c.coll.FindOne(ctx, bson.D{{Key: "_id", Value: key}, {Key: "tenantID", Value: tenantID}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read semantic result: %w", err)
	}
	return r.TaskIDs, true, nil
}

// Put stores a ranking (replacing an older one of the same query).
func (c *SemanticCache) Put(ctx context.Context, tenantID, key string, ids []bson.ObjectID) error {
	now := utc.Now()
	doc := SemanticResult{Key: key, TenantID: tenantID, TaskIDs: ids, At: now, ExpireAt: now.Add(semanticTTL)}
	if _, err := c.coll.ReplaceOne(ctx, bson.D{{Key: "_id", Value: key}}, doc, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("store semantic result: %w", err)
	}
	return nil
}
