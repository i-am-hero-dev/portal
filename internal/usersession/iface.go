// Package usersession keeps a server-side record of every browser session
// (the "user_sessions" collection) next to the Redis session the cookie
// points to. The record is what makes sessions listable and revocable, and
// it is where an area limit and a hard expiry live for a session approved
// from another device (see internal/devicelogin).
//
// The Redis session only carries a random handle to the record (RowID).
// The guard middleware loads the record on every request: no record (revoked,
// expired) means the session is destroyed and the request is signed out. So a
// revoke takes effect on the very next request, whichever device made it.
package usersession

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound means there is no (live) session record with that id.
var ErrNotFound = errors.New("session not found")

// Session is one signed-in browser.
type Session struct {
	// ID is a random 128-bit hex handle. It is NOT the cookie value, so a
	// copy of this collection cannot be replayed as a login.
	ID string `bson:"_id" json:"id"`
	// TenantID is the owner. UserID repeats it: the MVP has one tenant per user.
	TenantID string `bson:"tenantID" json:"tenantID"`
	UserID   string `bson:"userID" json:"userID"`
	// Label is "Chrome on macOS" (pkg/useragent), never the raw header.
	Label string `bson:"label" json:"label"`
	// IP is the address the session was created from.
	IP string `bson:"ip" json:"ip"`
	// Method is how the person signed in: google, github, apple, magic, device, dev.
	Method string `bson:"method" json:"method"`
	// Areas limits the session to these project areas; empty means all.
	Areas      []string  `bson:"areas,omitempty" json:"areas,omitempty"`
	CreatedAt  time.Time `bson:"createdAt" json:"createdAt"`
	LastSeenAt time.Time `bson:"lastSeenAt" json:"lastSeenAt"`
	// ExpiresAt is a hard end: the guard rejects the session after it and a
	// TTL index removes the record.
	ExpiresAt time.Time `bson:"expiresAt" json:"expiresAt"`
}

// Scoped reports whether the session is limited to some areas.
func (s *Session) Scoped() bool { return len(s.Areas) > 0 }

// Storage persists session records.
type Storage interface {
	Create(ctx context.Context, s *Session) error
	// FindByID returns ErrNotFound when the record is gone.
	FindByID(ctx context.Context, id string) (*Session, error)
	// ListByTenant returns the tenant's unexpired sessions, newest first.
	ListByTenant(ctx context.Context, now time.Time) ([]*Session, error)
	// Delete removes a record of the tenant in ctx; ErrNotFound when absent.
	Delete(ctx context.Context, id string) error
	// Touch sets lastSeenAt; a missing record is not an error.
	Touch(ctx context.Context, id string, at time.Time) error
	EnsureIndexes(ctx context.Context) error
}
