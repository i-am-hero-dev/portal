// Package push sends Web Push notifications to the owner's browsers (HERO-235).
//
// One event only: "an agent is waiting for you" (a hands-on run went to the
// waiting state). A browser opts in on the profile page; the subscription is
// stored per user and device, and the waiter sends the push from a Temporal
// activity (see internal/runner/temporal). The payload carries a title, the
// task key and a truncated task title, and a /t/KEY link, never the task
// description or any secret.
package push

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrDisabled        = errx.Validation("push notifications are not configured on this server")
	ErrBadSubscription = errx.Validation("invalid push subscription: need an https push endpoint on a public host and the p256dh and auth keys")
	ErrTooManyDevices  = errx.Validation("too many devices: remove one before adding another")
	ErrNotFound        = errx.NotFound("push subscription not found")
	// ErrEndpointTaken: the endpoint is registered by another account. It is
	// never moved to the caller: that would let anyone who learns an endpoint
	// URL take over (or silence) another tenant's device (HERO-264).
	ErrEndpointTaken = errx.Conflict("this device is already registered to another account")
	// ErrOutcomeUnknown: the push service got the whole request but no answer
	// came back, so the device may have been told.
	ErrOutcomeUnknown = errors.New("the push service did not answer")
	ErrNoDevices      = errx.Validation("no device is subscribed: enable notifications on this device first")
)

// MaxDevices is how many subscriptions one user may keep.
const MaxDevices = 10

// Storage persists subscriptions in "push_subscriptions". Hub methods use the
// session tenant; ListByTenant is for the waiter's activity and returns an
// error (never panics) when the context has no tenant.
type Storage interface {
	// Upsert stores a subscription by (tenant, endpoint) and returns
	// ErrEndpointTaken when another tenant already holds the endpoint.
	Upsert(ctx context.Context, s *model.Subscription) error
	ListByUser(ctx context.Context, userID string) ([]*model.Subscription, error)
	ListByTenant(ctx context.Context) ([]*model.Subscription, error)
	// ListForUser lists every device of the user across tenants: a person
	// notified about a task of a shared workspace enabled push in whichever
	// tenant they were in, and the notice must reach them there. The caller
	// passes the user's own id, never an id taken from a request.
	ListForUser(ctx context.Context, userID string) ([]*model.Subscription, error)
	DeleteByEndpoint(ctx context.Context, userID, endpoint string) error
	DeleteByID(ctx context.Context, userID string, id bson.ObjectID) error
	// Forget removes a subscription the push service reported as gone.
	Forget(ctx context.Context, id bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}

// Sender delivers one encrypted payload to one subscription and returns the
// push service's HTTP status (0 when there was no answer; the error is
// ErrOutcomeUnknown when the request had been sent in full).
type Sender interface {
	Send(ctx context.Context, sub *model.Subscription, payload []byte) (int, error)
}
