package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
)

var _ tenants.LeaveStorage = (*Mongo)(nil)

var (
	errNotMember    = errx.NotFound("This person is not a member of the tenant any more")
	errStillLeaving = errx.Conflict("You left this tenant a moment ago and your keys to it are still being removed. Press Join again in two minutes")
)

// ended matches the rows of memberships that ended.
var ended = bson.E{Key: fieldLeftAt, Value: bson.D{{Key: "$ne", Value: nil}}}

// EndMembership implements tenants.LeaveStorage.
func (m *Mongo) EndMembership(ctx context.Context, tenantID, userID, by bson.ObjectID, now time.Time) error {
	res, err := m.members.UpdateOne(ctx, bson.D{
		{Key: "tenantID", Value: tenantID}, {Key: fieldUserID, Value: userID},
		{Key: "role", Value: model.RoleMember}, {Key: fieldLeftAt, Value: nil},
	}, bson.D{{Key: "$set", Value: bson.D{{Key: fieldLeftAt, Value: now}, {Key: "leftBy", Value: by}}}})
	if err != nil {
		return fmt.Errorf("end membership: %w", err)
	}
	if res.MatchedCount == 0 {
		return errNotMember
	}
	return nil
}

// Leaving implements tenants.LeaveStorage.
func (m *Mongo) Leaving(ctx context.Context) ([]model.Member, error) {
	return m.readMembers(ctx, bson.D{ended})
}

// LeavingOne implements tenants.LeaveStorage.
func (m *Mongo) LeavingOne(ctx context.Context, tenantID, userID bson.ObjectID) (*model.Member, error) {
	var mem model.Member
	err := m.members.FindOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldUserID, Value: userID}, ended}).Decode(&mem)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errNotMember
	}
	if err != nil {
		return nil, fmt.Errorf("find ended membership: %w", err)
	}
	return &mem, nil
}

// Forget implements tenants.LeaveStorage.
func (m *Mongo) Forget(ctx context.Context, id bson.ObjectID) error {
	if _, err := m.members.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}, ended}); err != nil {
		return fmt.Errorf("forget ended membership: %w", err)
	}
	return nil
}
