package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/pkg/errx"
)

// UserDetail reads one account: the row, the sign-up record and the counts of
// what it holds. An unknown, deleted or demo user, or an id that is not a
// valid id, is NotFound.
func (m *Mongo) UserDetail(ctx context.Context, userID string) (*model.UserDetail, error) {
	oid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return nil, errx.NotFound("user not found")
	}
	var d userDoc
	err = m.users.FindOne(ctx, liveUsers(bson.E{Key: "_id", Value: oid})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("admin user: find: %w", err)
	}
	out := &model.UserDetail{User: d.toModel(), DisplayName: d.DisplayName, Signup: d.Signup}
	for _, p := range d.Providers {
		out.Providers = append(out.Providers, p.Provider)
	}
	one := []model.User{out.User}
	if err = m.addPlanAndTasks(ctx, one); err != nil {
		return nil, err
	}
	out.User = one[0]
	for _, c := range []struct {
		name   string
		coll   *mongo.Collection
		filter bson.D
		dst    *int64
	}{
		{"projects", m.projects, bson.D{{Key: "tenantID", Value: userID}, notSet("deletedAt")}, &out.Projects},
		{"runners", m.runners, bson.D{{Key: "tenantID", Value: userID}, notSet("revokedAt")}, &out.Runners},
		{"api tokens", m.tokens, bson.D{{Key: "tenantID", Value: userID}, notSet("revokedAt"), notSet("runID")}, &out.Tokens},
	} {
		if *c.dst, err = c.coll.CountDocuments(ctx, c.filter); err != nil {
			return nil, fmt.Errorf("admin user: count %s: %w", c.name, err)
		}
	}
	return out, nil
}
