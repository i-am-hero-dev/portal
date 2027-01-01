// Package storage keeps tenants and memberships in MongoDB.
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

// Mongo implements tenants.Storage on the "tenants", "tenant_members" and
// "tenant_invites" collections. They are cross-tenant: no tenant filter is applied.
type Mongo struct {
	tenants, members, invites *mongo.Collection
}

// Fields the queries of this package name often.
const (
	fieldUserID   = "userID"
	fieldJoinedAt = "joinedAt"
	fieldLeftAt   = "leftAt"
)

var _ tenants.Storage = (*Mongo)(nil)

// New binds the collections.
func New(s *mg.Session) *Mongo {
	return &Mongo{tenants: s.Collection("tenants"), members: s.Collection("tenant_members"), invites: s.Collection("tenant_invites")}
}

// EnsureIndexes makes a user a member of a tenant at most once, and lets the
// switcher list a user's tenants by userID and the plan limits those they own.
func (m *Mongo) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, m.members, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldUserID, Value: 1}}, Options: options.Index().SetUnique(true).SetName("tenant_user_unique")},
		{Keys: bson.D{{Key: fieldUserID, Value: 1}}, Options: options.Index().SetName("user")},
	}); err != nil {
		return fmt.Errorf("tenant_members indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, m.tenants, []mongo.IndexModel{
		{Keys: bson.D{{Key: "ownerID", Value: 1}}, Options: options.Index().SetName("owner")},
	}); err != nil {
		return fmt.Errorf("tenants indexes: %w", err)
	}
	return m.ensureInviteIndexes(ctx)
}

// EnsurePersonal upserts with $setOnInsert on the fixed keys (_id; tenantID +
// userID), so a repeat, or two sign-ins racing, leave one tenant and one
// membership, and a role changed later is not reset.
func (m *Mongo) EnsurePersonal(ctx context.Context, userID bson.ObjectID, now time.Time) error {
	_, err := m.tenants.UpdateOne(ctx, bson.D{{Key: "_id", Value: userID}}, bson.D{{Key: "$setOnInsert", Value: bson.D{
		{Key: "name", Value: model.PersonalName}, {Key: "ownerID", Value: userID},
		{Key: "personal", Value: true}, {Key: "createdAt", Value: now},
	}}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("ensure personal tenant: %w", err)
	}
	_, err = m.members.UpdateOne(ctx, bson.D{{Key: "tenantID", Value: userID}, {Key: fieldUserID, Value: userID}},
		bson.D{{Key: "$setOnInsert", Value: bson.D{{Key: "role", Value: model.RoleOwner}, {Key: fieldJoinedAt, Value: now}}}},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("ensure personal membership: %w", err)
	}
	return nil
}

// Get returns one tenant.
func (m *Mongo) Get(ctx context.Context, id bson.ObjectID) (*model.Tenant, error) {
	var t model.Tenant
	err := m.tenants.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("tenant not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get tenant: %w", err)
	}
	return &t, nil
}

// MemberRole returns the role of a user in a tenant.
func (m *Mongo) MemberRole(ctx context.Context, tenantID, userID bson.ObjectID) (model.Role, error) {
	var mem model.Member
	err := m.members.FindOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldUserID, Value: userID}, {Key: fieldLeftAt, Value: nil}}).Decode(&mem)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", errx.NotFound("not a member of this tenant")
	}
	if err != nil {
		return "", fmt.Errorf("member role: %w", err)
	}
	return mem.Role, nil
}

// ByIDs returns the tenants with these ids.
func (m *Mongo) ByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Tenant, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cur, err := m.tenants.Find(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}})
	if err != nil {
		return nil, fmt.Errorf("find tenants: %w", err)
	}
	var out []model.Tenant
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read tenants: %w", err)
	}
	return out, nil
}

// MembersOf lists the members of a tenant, oldest first.
func (m *Mongo) MembersOf(ctx context.Context, tenantID bson.ObjectID) ([]model.Member, error) {
	return m.findMembers(ctx, bson.D{{Key: "tenantID", Value: tenantID}})
}

// OwnedBy lists the ids of the tenants a user owns.
func (m *Mongo) OwnedBy(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error) {
	cur, err := m.tenants.Find(ctx, bson.D{{Key: "ownerID", Value: userID}}, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find owned tenants: %w", err)
	}
	var rows []model.Tenant
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("read owned tenants: %w", err)
	}
	ids := make([]bson.ObjectID, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	return ids, nil
}

// MembershipsOf lists a user's memberships: the personal tenant (the one whose
// id is the user's) first, then the others by join date.
func (m *Mongo) MembershipsOf(ctx context.Context, userID bson.ObjectID) ([]model.Member, error) {
	list, err := m.findMembers(ctx, bson.D{{Key: fieldUserID, Value: userID}})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].TenantID == userID {
			list[0], list[i] = list[i], list[0]
			break
		}
	}
	return list, nil
}

// findMembers leaves out those whose membership has ended.
func (m *Mongo) findMembers(ctx context.Context, filter bson.D) ([]model.Member, error) {
	return m.readMembers(ctx, append(filter, bson.E{Key: fieldLeftAt, Value: nil}))
}

func (m *Mongo) readMembers(ctx context.Context, filter bson.D) ([]model.Member, error) {
	cur, err := m.members.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: fieldJoinedAt, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find members: %w", err)
	}
	var out []model.Member
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read members: %w", err)
	}
	return out, nil
}
