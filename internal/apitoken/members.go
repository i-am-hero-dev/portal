package apitoken

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MemberKey is what a tenant's owner is told about another member's key:
// enough to decide whether to revoke it. Its name, prefix and address stay the
// member's own; they often say which machine or client the key is for.
type MemberKey struct {
	ID bson.ObjectID
	// KeyID is the short label the task activity shows next to the key's work.
	KeyID string
	// PersonID is the member who made the key.
	PersonID  string
	Role      string // a model.KeyRole, "" for scopes chosen one by one
	Scopes    []string
	ActorType string
	// Areas limit the key; Computer marks the key of a machine (`iamhero login`),
	// which has to sign in again when it is revoked.
	Areas      []string
	Computer   bool
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// TenantOwners tells who owns a tenant (tenants.Service).
type TenantOwners interface {
	OwnerOf(ctx context.Context, tenantID string) (string, error)
}

// Members tells who belongs to a tenant (tenants.Service).
type Members interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// MemberKeys is for the owner of a shared tenant: to see that other members'
// keys to it exist, and to revoke one.
type MemberKeys interface {
	// MemberKeys lists the other members' active keys, newest first; nothing
	// for anybody but the signed-in owner of a shared tenant.
	MemberKeys(ctx context.Context) ([]MemberKey, error)
	// RevokeMemberKey revokes one of them; ErrMemberKeyGone when it
	// was revoked before, ErrTokenNotFound for a key this tenant does not have
	// and for anybody but that owner.
	RevokeMemberKey(ctx context.Context, id string) error
}
