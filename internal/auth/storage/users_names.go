package storage

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/auth/model"
)

// DisplayNames gives the names of these people by user id, in one read and
// with nothing else of the record. Someone without a name, or not known, is
// left out. It does not check who asks: the caller passes only people whose
// name the reader may see (members of a shared tenant, the author of an invite).
func (s *MongoStorage) DisplayNames(ctx context.Context, ids []string) (map[string]string, error) {
	oids := make([]bson.ObjectID, 0, len(ids))
	for _, id := range ids {
		if oid, err := bson.ObjectIDFromHex(id); err == nil {
			oids = append(oids, oid)
		}
	}
	out := make(map[string]string, len(oids))
	if len(oids) == 0 {
		return out, nil
	}
	cur, err := s.coll.Find(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: oids}}}},
		options.Find().SetProjection(bson.D{{Key: "displayName", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find names: %w", err)
	}
	var users []model.User
	if err := cur.All(ctx, &users); err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
	for i := range users {
		if name := strings.TrimSpace(users[i].DisplayName); name != "" {
			out[users[i].IDHex()] = name
		}
	}
	return out, nil
}
