// Package model holds the data of tenants: the unit that owns projects, tasks
// and everything else filtered by tenantID, and who belongs to it.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Role is what a member may do in a tenant. Only the owner invites, removes
// members, changes the workflow and billing; a member works with the content.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleMember Role = "member"
)

// Valid reports whether r is one of the two roles.
func (r Role) Valid() bool { return r == RoleOwner || r == RoleMember }

// PersonalName is the name of the tenant every user gets at sign-up. It does
// not hold the user's name or e-mail: the owner's account says who it is.
const PersonalName = "Personal"

// Tenant is one workspace. Every user keeps a personal tenant whose _id is the
// user's own id, so every tenantID already stored on tasks and projects (which
// is the user's id in hex) points at a tenant without any document changing.
// A shared tenant (a later step) gets a new id.
type Tenant struct {
	// ID is the tenant id; hex of it is the tenantID written on documents.
	ID bson.ObjectID `bson:"_id" json:"id"`
	// Name is shown in the tenant switcher.
	Name string `bson:"name" json:"name"`
	// OwnerID is the user who owns it; the plan of the tenant is the plan of
	// this user.
	OwnerID bson.ObjectID `bson:"ownerID" json:"ownerID"`
	// Personal marks the tenant made for a user at sign-up; it cannot be shared
	// out or deleted separately from the user.
	Personal  bool      `bson:"personal" json:"personal"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
}

// TenantID is the id as written in the tenantID field of other documents.
func (t Tenant) TenantID() string { return t.ID.Hex() }

// Member ties a user to a tenant with a role. A user may be a member of
// several tenants and always of their personal one, as its owner.
type Member struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID bson.ObjectID `bson:"tenantID" json:"tenantID"`
	UserID   bson.ObjectID `bson:"userID" json:"userID"`
	Role     Role          `bson:"role" json:"role"`
	JoinedAt time.Time     `bson:"joinedAt" json:"joinedAt"`
	// LeftAt ends the membership: from this write on the person is no member.
	// The row stays until their keys, claims and tasks here are cleaned up.
	LeftAt *time.Time `bson:"leftAt,omitempty" json:"-"`
	// LeftBy is who ended it: the person, or the owner who removed them.
	LeftBy *bson.ObjectID `bson:"leftBy,omitempty" json:"-"`
}
