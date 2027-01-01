package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Rollbacks returns when each rollback of production was first told of in the project,
// for those at or after since. One can leave several marks, days apart: it is grouped by
// its id before the time is looked at, or a late mark would make an old rollback a new
// one. A cleared mark counts too, the rollback happened all the same.
func (s *Marks) Rollbacks(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]time.Time, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	cur, err := s.coll.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: mg.WithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: fieldRollback, Value: bson.D{{Key: "$gt", Value: ""}}}})}},
		{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$" + fieldRollback}, {Key: "first", Value: bson.D{{Key: "$min", Value: "$at"}}}}}},
		{{Key: "$match", Value: bson.D{{Key: "first", Value: bson.D{{Key: "$gte", Value: since}}}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("find rollbacks: %w", err)
	}
	var rows []struct {
		First time.Time `bson:"first"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode rollbacks: %w", err)
	}
	out := make([]time.Time, len(rows))
	for i := range rows {
		out[i] = rows[i].First
	}
	return out, nil
}
