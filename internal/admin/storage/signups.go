package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/admin/model"
	authmodel "iamhero.dev/internal/auth/model"
)

// maxSignupRows caps one read of the panel. It is far above what a product
// of this size signs up in 30 days; past it the panel would undercount, and
// it is the moment to move the grouping into an aggregation.
const maxSignupRows = 50000

// SignupRows reads when and how each live account signed up since from. Only
// the two fields the panel groups by are fetched.
func (m *Mongo) SignupRows(ctx context.Context, from time.Time) ([]model.SignupRow, error) {
	cur, err := m.users.Find(ctx, liveUsers(since("createdAt", from)), options.Find().
		SetProjection(bson.D{{Key: "createdAt", Value: 1}, {Key: "signup", Value: 1}}).
		SetLimit(maxSignupRows))
	if err != nil {
		return nil, fmt.Errorf("admin signups: find: %w", err)
	}
	var docs []struct {
		CreatedAt time.Time         `bson:"createdAt"`
		Signup    *authmodel.Signup `bson:"signup"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("admin signups: read: %w", err)
	}
	out := make([]model.SignupRow, 0, len(docs))
	for _, d := range docs {
		out = append(out, model.SignupRow{CreatedAt: d.CreatedAt, Signup: d.Signup})
	}
	return out, nil
}
