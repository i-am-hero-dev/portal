package embedding

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ByTenant returns every stored vector of one tenant made by model, keyed by
// task id hex. Only the background ranking calls it (in the waiter, never in
// a request): it reads all of the tenant's vectors.
func (s *Store) ByTenant(ctx context.Context, tenantID, model string) (map[string][]float32, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "model", Value: model}},
		options.Find().SetProjection(bson.D{{Key: "values", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find tenant vectors: %w", err)
	}
	var docs []Vector
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode tenant vectors: %w", err)
	}
	out := make(map[string][]float32, len(docs))
	for i := range docs {
		out[docs[i].TaskID.Hex()] = docs[i].Values
	}
	return out, nil
}
