package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

var _ tenants.InviteStorage = (*Mongo)(nil)

var errNoInvite = errx.NotFound("This invite link cannot be revoked: somebody used it, or it is gone already")

// ensureInviteIndexes finds a link by its token and a tenant's links by the
// tenant, and lets MongoDB drop a record some time after the link expired.
func (m *Mongo) ensureInviteIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, m.invites, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tokenHash", Value: 1}}, Options: options.Index().SetUnique(true).SetName("token_unique")},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}, Options: options.Index().SetName("tenant_created")},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetName("kept").SetExpireAfterSeconds(int32(model.InviteKept / time.Second))},
	})
	if err != nil {
		return fmt.Errorf("tenant_invites indexes: %w", err)
	}
	return nil
}

// CreateShared writes the membership first: a failure in between leaves a
// membership without a tenant, which no list offers, and not a tenant that
// nobody can open.
func (m *Mongo) CreateShared(ctx context.Context, t *model.Tenant) error {
	owner := model.Member{ID: bson.NewObjectID(), TenantID: t.ID, UserID: t.OwnerID, Role: model.RoleOwner, JoinedAt: t.CreatedAt}
	if _, err := m.members.InsertOne(ctx, owner); err != nil {
		return fmt.Errorf("add the owner of a shared tenant: %w", err)
	}
	if _, err := m.tenants.InsertOne(ctx, t); err != nil {
		return fmt.Errorf("create shared tenant: %w", err)
	}
	return nil
}

// AddMember upserts on the unique pair (tenant, user), so a repeat changes
// neither the role nor the date. The row of a person who left is not matched
// and makes the insert a duplicate: they can join again once it is gone.
func (m *Mongo) AddMember(ctx context.Context, tenantID, userID bson.ObjectID, now time.Time) error {
	_, err := m.members.UpdateOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldUserID, Value: userID}, {Key: fieldLeftAt, Value: nil}},
		bson.D{{Key: "$setOnInsert", Value: bson.D{{Key: "role", Value: model.RoleMember}, {Key: fieldJoinedAt, Value: now}}}},
		options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		// Two joins at once end here as well: the row of the other one is live.
		if _, rerr := m.MemberRole(ctx, tenantID, userID); rerr == nil {
			return nil
		}
		return errStillLeaving
	}
	if err != nil {
		return fmt.Errorf("add member: %w", err)
	}
	return nil
}

// InsertInvite stores a new link.
func (m *Mongo) InsertInvite(ctx context.Context, inv *model.Invite) error {
	if _, err := m.invites.InsertOne(ctx, inv); err != nil {
		return fmt.Errorf("store invite: %w", err)
	}
	return nil
}

// InviteByHash finds a link by the hash of its token.
func (m *Mongo) InviteByHash(ctx context.Context, hash string) (*model.Invite, error) {
	var inv model.Invite
	err := m.invites.FindOne(ctx, bson.D{{Key: "tokenHash", Value: hash}}).Decode(&inv)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errNoInvite
	}
	if err != nil {
		return nil, fmt.Errorf("find invite: %w", err)
	}
	return &inv, nil
}

// TakeInvite is one conditional update, so MongoDB decides who was first.
func (m *Mongo) TakeInvite(ctx context.Context, id, userID bson.ObjectID, now time.Time) error {
	res, err := m.invites.UpdateOne(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: now}}},
		{Key: fieldJoinedAt, Value: nil},
		{Key: "usedBy", Value: bson.D{{Key: "$in", Value: bson.A{nil, userID}}}},
	}, bson.D{{Key: "$set", Value: bson.D{{Key: "usedBy", Value: userID}}}})
	if err != nil {
		return fmt.Errorf("take invite: %w", err)
	}
	if res.MatchedCount == 0 {
		return errNoInvite
	}
	return nil
}

// CloseInvite notes the join.
func (m *Mongo) CloseInvite(ctx context.Context, id bson.ObjectID, now time.Time) error {
	res, err := m.invites.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: fieldJoinedAt, Value: now}}}})
	if err != nil {
		return fmt.Errorf("close invite: %w", err)
	}
	if res.MatchedCount == 0 {
		return errNoInvite
	}
	return nil
}

// MembersOfAll lists the members of several tenants, oldest first.
func (m *Mongo) MembersOfAll(ctx context.Context, tenantIDs []bson.ObjectID) ([]model.Member, error) {
	if len(tenantIDs) == 0 {
		return nil, nil
	}
	return m.findMembers(ctx, bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}})
}

// OpenInvites lists the links that still let somebody in.
func (m *Mongo) OpenInvites(ctx context.Context, tenantIDs []bson.ObjectID, now time.Time) ([]model.Invite, error) {
	if len(tenantIDs) == 0 {
		return nil, nil
	}
	cur, err := m.invites.Find(ctx, bson.D{
		{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}, {Key: fieldJoinedAt, Value: nil},
		{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: now}}},
	}, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find invites: %w", err)
	}
	var out []model.Invite
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read invites: %w", err)
	}
	return out, nil
}

// DeleteInvite and TakeInvite both ask for a link nobody has taken and change it
// in one write, so MongoDB lets only one of them through.
func (m *Mongo) DeleteInvite(ctx context.Context, tenantID, id bson.ObjectID) error {
	res, err := m.invites.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: "usedBy", Value: nil}})
	if err != nil {
		return fmt.Errorf("delete invite: %w", err)
	}
	if res.DeletedCount == 0 {
		return errNoInvite
	}
	return nil
}
