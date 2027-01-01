package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/admin/model"
	authmodel "iamhero.dev/internal/auth/model"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/errx"
)

// userDoc is the part of a user record the Users panel reads.
type userDoc struct {
	ID          bson.ObjectID     `bson:"_id"`
	Email       string            `bson:"email"`
	DisplayName string            `bson:"displayName"`
	RateTier    string            `bson:"rateTier"`
	CreatedAt   time.Time         `bson:"createdAt"`
	LastSeenAt  *time.Time        `bson:"lastSeenAt"`
	Signup      *authmodel.Signup `bson:"signup"`
	Providers   []struct {
		Provider string `bson:"provider"`
	} `bson:"authProviders"`
}

func (d *userDoc) toModel() model.User {
	return model.User{
		ID: d.ID.Hex(), Email: d.Email, CreatedAt: d.CreatedAt, LastSeenAt: d.LastSeenAt,
		RateTier: bmodel.RateTier(d.RateTier).Normalize(),
		Source:   model.SourceOf(d.Signup), Plan: bmodel.PlanFree,
	}
}

// liveUsers is the real, not deleted accounts (the demo account is left out:
// it is visitors playing and has no level to change).
func liveUsers(extra ...bson.E) bson.D {
	return and(append([]bson.E{notSet("deletedAt")}, extra...)...)
}

// ListUsers returns up to limit users, newest first. A non-empty emailPart
// keeps only users whose e-mail contains it (case-insensitive, literal text:
// the input is quoted, never used as a pattern).
func (m *Mongo) ListUsers(ctx context.Context, emailPart string, limit int) ([]model.User, error) {
	var extra []bson.E
	if emailPart != "" {
		extra = append(extra, bson.E{Key: "email", Value: bson.D{
			{Key: "$regex", Value: regexp.QuoteMeta(emailPart)}, {Key: "$options", Value: "i"},
		}})
	}
	cur, err := m.users.Find(ctx, liveUsers(extra...),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("admin users: find: %w", err)
	}
	var docs []userDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("admin users: read: %w", err)
	}
	out := make([]model.User, 0, len(docs))
	for i := range docs {
		out = append(out, docs[i].toModel())
	}
	if err := m.addPlanAndTasks(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetRateTier stores the level of one user and returns the updated row. An
// unknown, deleted or demo user is NotFound.
func (m *Mongo) SetRateTier(ctx context.Context, userID string, tier bmodel.RateTier) (*model.User, error) {
	oid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return nil, errx.NotFound("user not found")
	}
	var d userDoc
	err = m.users.FindOneAndUpdate(ctx, liveUsers(bson.E{Key: "_id", Value: oid}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "rateTier", Value: string(tier)}}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("admin users: set rate tier: %w", err)
	}
	u := d.toModel()
	return &u, nil
}

// RateTierOf is the level of a tenant (its id is the user's id). It is what
// the request limiter asks; a tenant that is not a user (the demo, a system
// id) is simple.
func (m *Mongo) RateTierOf(ctx context.Context, tenantID string) (bmodel.RateTier, error) {
	oid, perr := bson.ObjectIDFromHex(tenantID)
	if perr != nil {
		// Not a user id (the demo tenant, a system id): it has no level to read.
		return bmodel.RateSimple, nil //nolint:nilerr // a non-user tenant is simple by definition
	}
	var d userDoc
	err := m.users.FindOne(ctx, bson.D{{Key: "_id", Value: oid}},
		options.FindOne().SetProjection(bson.D{{Key: "rateTier", Value: 1}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return bmodel.RateSimple, nil
	}
	if err != nil {
		return bmodel.RateSimple, fmt.Errorf("admin users: rate tier of %s: %w", tenantID, err)
	}
	return bmodel.RateTier(d.RateTier).Normalize(), nil
}
