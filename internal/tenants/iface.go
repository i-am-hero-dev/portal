// Package tenants is the tenant registry: which tenants exist and who belongs
// to them. Documents of the other domains are still filtered by their own
// tenantID field; nothing here changes that. The collections are cross-tenant
// by nature (a user's memberships span tenants), so storage reads them with
// explicit filters, not through the tenant filter helpers.
package tenants

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants/model"
)

// Storage persists tenants and memberships.
type Storage interface {
	InviteStorage
	LeaveStorage
	// EnsurePersonal makes the personal tenant of a user and the user's owner
	// membership in it. It is idempotent: a second call changes nothing, and
	// it never overwrites a tenant or a role that already exists.
	EnsurePersonal(ctx context.Context, userID bson.ObjectID, now time.Time) error
	// Get returns a tenant; an unknown id is NotFound.
	Get(ctx context.Context, id bson.ObjectID) (*model.Tenant, error)
	// MembersOf lists the members of a tenant.
	MembersOf(ctx context.Context, tenantID bson.ObjectID) ([]model.Member, error)
	// MemberRole is the role of a user in a tenant; a user who is not a
	// member is NotFound.
	MemberRole(ctx context.Context, tenantID, userID bson.ObjectID) (model.Role, error)
	// ByIDs returns the tenants with these ids (unknown ids are left out).
	ByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Tenant, error)
	// OwnedBy lists the ids of the tenants the user owns, the personal one included.
	OwnedBy(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error)
	// MembershipsOf lists a user's memberships, personal tenant first.
	MembershipsOf(ctx context.Context, userID bson.ObjectID) ([]model.Member, error)
}

// Choice is one tenant a user may work in, as the switcher lists it.
type Choice struct {
	ID       string
	Name     string
	Personal bool
	Role     model.Role
}

// Service is what the other domains use.
type Service interface {
	// Choices lists the tenants a user belongs to, personal first. A user whose
	// personal tenant record is missing gets it made first, so the list is
	// never empty for a real user.
	Choices(ctx context.Context, userID string) ([]Choice, error)
	// IsMember reports whether the user belongs to the tenant (both hex ids).
	// A malformed id is a plain "no".
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
	// OwnerOf is the user id of the tenant's owner. A personal tenant, and an id
	// the registry does not know (made before it, or no user at all), is its own.
	OwnerOf(ctx context.Context, tenantID string) (string, error)
	// OwnedBy lists the tenants the user owns (hex ids). Their personal tenant is
	// always one of them, also when the registry has no row for it.
	OwnedBy(ctx context.Context, userID string) ([]string, error)
	// EnsurePersonal makes the personal tenant of the user with this hex id;
	// idempotent, safe to call on every sign-in.
	EnsurePersonal(ctx context.Context, userID string) error
}
