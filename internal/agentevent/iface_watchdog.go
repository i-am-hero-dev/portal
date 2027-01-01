package agentevent

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// StallStorage keeps stall episodes and answers the watchdog's cross-tenant
// questions. Unlike the rest of this package it is not scoped by the tenant
// in ctx: the watchdog runs in the waiter, which has no session, so every
// method names its tenant (or reads all of them on purpose).
type StallStorage interface {
	// SilentHolders returns sessions that hold a task, have an open turn and
	// had no event since `silentBefore` (and some since `since`), in all
	// tenants. The candidates still need EstimateOf: waiting sessions are in
	// this list too.
	SilentHolders(ctx context.Context, silentBefore, since time.Time, limit int) ([]model.Session, error)
	// OpenStall records an episode. created is false when the episode
	// (same tenant, session and last event) already exists, so a rerun or a
	// restart finds it instead of adding a second one. One that was closed with
	// StallMachineGone is opened again, and created is true for one caller: it
	// keeps the time it was found and what the owner was told.
	OpenStall(ctx context.Context, st *model.Stall) (created bool, err error)
	// OpenStalls lists episodes not closed yet, in all tenants, by id
	// ascending, those with an id after `after` (zero: from the start); the
	// caller pages by passing the last id it got.
	OpenStalls(ctx context.Context, after bson.ObjectID, limit int) ([]model.Stall, error)
	// OpenStallsOf lists the open episodes of one tenant (the Sessions page).
	OpenStallsOf(ctx context.Context, tenantID string) ([]model.Stall, error)
	// CloseStall marks the episode closed with the reason it ended ("" when
	// the session simply spoke again); closing a closed one is a no-op.
	CloseStall(ctx context.Context, id bson.ObjectID, at time.Time, why string) error
	// SessionOf reads one session of a tenant; ErrSessionNotFound if absent.
	SessionOf(ctx context.Context, tenantID, sessionID string) (*model.Session, error)
	// PendingStalls lists, oldest first, the open episodes that still need a
	// push: no push state yet, or a "sending" claim older than lease (or one
	// without a timestamp, written before leases existed) and whose backoff
	// (nextTryAt) has passed. Episodes already sent never appear, however many
	// there are, and ones that keep failing wait out their backoff, so neither
	// crowds a newer pending episode out of the limit. Ordered by nextTryAt
	// (never tried first), then detectedAt.
	PendingStalls(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]model.Stall, error)
	// ClaimNotify takes the right to push for an OPEN episode that is pending
	// (as in PendingStalls) and returns the token of the new claim; ok is
	// false when another run holds it, it was pushed, or it was closed.
	ClaimNotify(ctx context.Context, id bson.ObjectID, now time.Time, lease time.Duration) (token bson.ObjectID, ok bool, err error)
	// BeginDelivery is the last step before the push leaves: the claim becomes
	// "delivering", which no other run takes over, so the episode is pushed at
	// most once whatever happens next. owned is false, and nothing may be
	// pushed, when the claim no longer carries token or the episode was closed.
	BeginDelivery(ctx context.Context, id, token bson.ObjectID) (owned bool, err error)
	// MarkNotified records that the push went out; it applies only to a
	// delivery begun with token (owned is false otherwise).
	MarkNotified(ctx context.Context, id, token bson.ObjectID) (owned bool, err error)
	// ReleaseNotify drops a claim without counting an attempt (the episode
	// was closed instead of pushed); like MarkNotified it only touches a
	// claim with this token.
	ReleaseNotify(ctx context.Context, id, token bson.ObjectID) error
	// RetryNotify drops a claim whose push failed or reached no device:
	// attempts goes up and the episode waits until nextTryAt. Token-conditional,
	// also after BeginDelivery.
	RetryNotify(ctx context.Context, id, token bson.ObjectID, nextTryAt time.Time) error
	EnsureIndexes(ctx context.Context) error
}
