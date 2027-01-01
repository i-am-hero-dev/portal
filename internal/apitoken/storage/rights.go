package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// KeyRights are the rights of the person's keys by key id, of revoked ones too: a session
// that reported with one stays what it was.
func (s *MongoStorage) KeyRights(ctx context.Context) (map[string]model.Rights, error) {
	if tenant.Get(ctx) == "" { // the waiter asks too: an error, never an unscoped read
		return nil, errors.New("read the rights of keys: no tenant")
	}
	fields := bson.D{{Key: "role", Value: 1}, {Key: "scopes", Value: 1}, {Key: "runID", Value: 1}}
	// One batch: the first is 101 keys, and a page that waits for this should not go twice.
	opts := options.Find().SetProjection(fields).SetBatchSize(1000)
	cur, err := s.coll.Find(ctx, mg.WithTenant(ctx, ownedBy(ctx, bson.D{})), opts)
	if err != nil {
		return nil, fmt.Errorf("find the rights of keys: %w", err)
	}
	var found []model.Token
	if err := cur.All(ctx, &found); err != nil {
		return nil, fmt.Errorf("decode the rights of keys: %w", err)
	}
	rights := make(map[string]model.Rights, len(found))
	for i := range found {
		rights[found[i].ID.Hex()] = found[i].Rights()
	}
	return rights, nil
}
