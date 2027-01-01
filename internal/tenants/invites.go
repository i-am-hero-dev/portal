package tenants

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants/model"
)

// InviteStorage persists shared tenants, the people who join them and the
// links they join by.
type InviteStorage interface {
	// CreateShared stores a shared tenant and its owner's membership.
	CreateShared(ctx context.Context, t *model.Tenant) error
	// AddMember makes the user a member. A person who already belongs to the
	// tenant keeps their role.
	AddMember(ctx context.Context, tenantID, userID bson.ObjectID, now time.Time) error
	// InsertInvite stores a new link.
	InsertInvite(ctx context.Context, inv *model.Invite) error
	// InviteByHash finds a link by the hash of its token; unknown is NotFound.
	InviteByHash(ctx context.Context, hash string) (*model.Invite, error)
	// TakeInvite gives the link to one person, atomically: of several people
	// who open it at once one gets it, the others get NotFound. The person who
	// has it but has not joined yet may take it again.
	TakeInvite(ctx context.Context, id, userID bson.ObjectID, now time.Time) error
	// CloseInvite notes that the person who took the link is a member now.
	CloseInvite(ctx context.Context, id bson.ObjectID, now time.Time) error
	// MembersOfAll lists the members of several tenants, oldest first.
	MembersOfAll(ctx context.Context, tenantIDs []bson.ObjectID) ([]model.Member, error)
	// OpenInvites lists the unexpired links of these tenants, newest first: the
	// free ones and those somebody took without becoming a member yet.
	OpenInvites(ctx context.Context, tenantIDs []bson.ObjectID, now time.Time) ([]model.Invite, error)
	// DeleteInvite revokes a link of the tenant that nobody has taken, in one
	// write; a taken or unknown one is NotFound.
	DeleteInvite(ctx context.Context, tenantID, id bson.ObjectID) error
}

// InviteState is what a link means for the person who opened it.
type InviteState string

const (
	InviteOpen    InviteState = "open"    // they can join
	InviteMember  InviteState = "member"  // they already belong to the tenant
	InviteExpired InviteState = "expired" // older than model.InviteTTL
	InviteUsed    InviteState = "used"    // somebody joined with it
	InviteUnknown InviteState = "unknown" // never made, or cancelled
)

// InviteView is a link as its visitor sees it. The tenant is filled only for
// the states open and member: a dead link does not tell whose it was.
type InviteView struct {
	State      InviteState
	TenantID   string
	TenantName string
	InviterID  string
	ExpiresAt  time.Time
}

// SharedTenant is one shared tenant on the settings page of a member.
type SharedTenant struct {
	ID      string
	Name    string
	Role    model.Role
	Members []model.Member
	// Invites are the open links; only the owner gets them.
	Invites []model.Invite
}

// Inviter makes shared tenants and brings people into them.
type Inviter interface {
	// CreateShared makes a shared tenant owned by the user and returns its id.
	CreateShared(ctx context.Context, userID, name string) (string, error)
	// Shared lists the user's shared tenants with their members.
	Shared(ctx context.Context, userID string) ([]SharedTenant, error)
	// Invite makes a link into the tenant. Only its owner may; the returned
	// token is not stored and cannot be read again.
	Invite(ctx context.Context, tenantID, userID string) (token string, inv *model.Invite, err error)
	// CancelInvite removes an open link. Only the owner of the tenant may.
	CancelInvite(ctx context.Context, tenantID, userID, inviteID string) error
	// LookInvite says what the link means for the user ("" = signed out) and
	// changes nothing.
	LookInvite(ctx context.Context, token, userID string) (*InviteView, error)
	// Join uses the link up and makes the user a member. Any state but
	// InviteOpen in the answer means nothing was changed.
	Join(ctx context.Context, token, userID string) (*InviteView, error)
}
