package tenants

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants/model"
)

// LeaveStorage ends memberships. A membership ends with one write; what the
// person had in the tenant is cleaned up after it, and the row says that this
// is still to be done.
type LeaveStorage interface {
	// EndMembership ends the membership of a member who is not the owner. From
	// this write on no other method lists them. Not a member, or the owner:
	// NotFound.
	EndMembership(ctx context.Context, tenantID, userID, by bson.ObjectID, now time.Time) error
	// Leaving lists the ended memberships that are not cleaned up yet.
	Leaving(ctx context.Context) ([]model.Member, error)
	// LeavingOne is one of them; NotFound when it is cleaned up, or the person
	// never left.
	LeavingOne(ctx context.Context, tenantID, userID bson.ObjectID) (*model.Member, error)
	// Forget deletes the row of an ended membership; the person may join again.
	Forget(ctx context.Context, id bson.ObjectID) error
}

// Leaver ends memberships.
type Leaver interface {
	// Leave takes the user out of a shared tenant. Its owner is refused.
	Leave(ctx context.Context, tenantID, userID string) error
	// Remove takes a member out. Only the owner of the tenant may.
	Remove(ctx context.Context, tenantID, ownerID, memberID string) error
}
