package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// InviteTTL is how long an invite link works.
const InviteTTL = 7 * 24 * time.Hour

// InviteKept is how long the record outlives the link, so that a late visitor
// reads "expired" or "used" and not "no such link".
const InviteKept = 30 * 24 * time.Hour

// Invite is a one-time link into a shared tenant. The link carries a random
// token; only its hash is stored, so reading the database gives no way in.
type Invite struct {
	ID        bson.ObjectID `bson:"_id" json:"id"`
	TokenHash string        `bson:"tokenHash" json:"-"`
	// Hint is the start of the token: it tells two open links apart in the
	// owner's list and is far too short to guess the rest from.
	Hint      string        `bson:"hint" json:"hint"`
	TenantID  bson.ObjectID `bson:"tenantID" json:"tenantID"`
	CreatedBy bson.ObjectID `bson:"createdBy" json:"createdBy"`
	CreatedAt time.Time     `bson:"createdAt" json:"createdAt"`
	ExpiresAt time.Time     `bson:"expiresAt" json:"expiresAt"`
	// UsedBy is the person who took the link. Setting it is the join: one write
	// decides between two people, and between a person and a revoke.
	UsedBy *bson.ObjectID `bson:"usedBy,omitempty" json:"usedBy,omitempty"`
	// JoinedAt is set after the membership is written. A link that is taken but
	// not joined (the hub died in between) still works for the same person;
	// once joined it never works again, also not for a member who was removed.
	JoinedAt *time.Time `bson:"joinedAt,omitempty" json:"joinedAt,omitempty"`
	// TenantName is filled for a link that was just made; it is not stored.
	TenantName string `bson:"-" json:"-"`
}

// OpenFor reports whether the link still lets this person in.
func (i *Invite) OpenFor(userID bson.ObjectID, now time.Time) bool {
	return now.Before(i.ExpiresAt) && !i.TakenFor(userID)
}

// TakenFor reports whether the link is used up from this person's side. The
// zero id is a signed-out visitor: they may be the one who took the link and
// has not joined yet, so they are let through to the sign-in.
func (i *Invite) TakenFor(userID bson.ObjectID) bool {
	return i.JoinedAt != nil || (i.UsedBy != nil && !userID.IsZero() && *i.UsedBy != userID)
}
