// Package demo is the shared demo of iamhero (HERO-259): one tenant that
// anybody can enter without signing in ("Try the demo"), look at and change,
// and that is put back to the seeded state at the top of every hour.
//
// The pieces:
//
//   - reset.go, seed_*.go: the Resetter wipes the demo tenant's rows in every
//     tenant-scoped collection (collections.go) and seeds the sample content.
//     The first run is a seed migration (027), then a Temporal schedule in the
//     waiter runs it hourly (temporal/).
//   - handler.go: POST /demo starts a normal session of the demo user, marked
//     with Method "demo".
//   - restrict.go: a demo session gets 403 on routes that touch identity or
//     the outside world; the banner and the per-visitor rate limit key come
//     from the same mark.
//
// The demo user is an ordinary user of an ordinary tenant (plan "demo"): it
// can reach no other tenant, because nothing in the app lets a session do
// that. All rules live in the layers that already enforce them; this package
// only provisions the account and its data.
package demo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Blobs deletes the bytes of an attachment kept outside MongoDB (R2). Nil
// when attachments are stored in MongoDB, then deleting the rows is enough.
type Blobs interface {
	Delete(ctx context.Context, key string) error
}

// Resetter puts the demo tenant back to the seeded state.
type Resetter struct {
	ses   *mg.Session
	blobs Blobs
	log   *zap.Logger
	// now is replaceable so tests get dates they can assert on.
	now func() time.Time
}

// New creates the resetter. blobs may be nil.
func New(ses *mg.Session, blobs Blobs, log *zap.Logger) (*Resetter, error) {
	if ses == nil || log == nil {
		return nil, errors.New("demo: session and logger are required")
	}
	return &Resetter{ses: ses, blobs: blobs, log: log, now: utc.Now}, nil
}

// SetNow replaces the clock (tests only).
func (r *Resetter) SetNow(f func() time.Time) { r.now = f }

// Reset deletes everything of the demo tenant and seeds it again. It is safe
// to run any number of times and after a failure half way: the wipe is
// unconditional and the seed starts from empty, so a retried run ends in the
// same state as a clean one. For a few seconds the demo is empty or partial;
// that is the price of not needing a second copy of the data.
//
// Demo sessions (user_sessions) and the user and subscription records are
// kept: a visitor in the middle of a click is not signed out by the reset.
func (r *Resetter) Reset(ctx context.Context) error {
	r.deleteBlobs(ctx)
	for _, name := range wiped {
		field := "tenantID"
		if f, ok := ownerField[name]; ok {
			field = f
		}
		res, err := r.ses.Collection(name).DeleteMany(ctx, bson.D{{Key: field, Value: demomode.UserID}})
		if err != nil {
			return fmt.Errorf("wipe %s: %w", name, err)
		}
		if res.DeletedCount > 0 {
			logctx.L(ctx, r.log).Debug("demo reset: wiped", zap.String("collection", name), zap.Int64("rows", res.DeletedCount))
		}
	}
	if err := r.seed(ctx); err != nil {
		return err
	}
	logctx.L(ctx, r.log).Info("demo reset: done", zap.Time("next", demomode.NextReset(r.now())))
	return nil
}

// deleteBlobs removes the R2 objects of the demo tenant's attachments. A
// failure is logged and does not stop the reset: an orphaned object costs a
// few bytes, a reset that never completes leaves the demo dirty.
func (r *Resetter) deleteBlobs(ctx context.Context) {
	if r.blobs == nil {
		return
	}
	cur, err := r.ses.Collection("attachments").Find(ctx, bson.D{{Key: "tenantID", Value: demomode.UserID}})
	if err != nil {
		logctx.L(ctx, r.log).Warn("demo reset: list attachments for blob cleanup failed", zap.Error(err))
		return
	}
	var rows []struct {
		Key string `bson:"key"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		logctx.L(ctx, r.log).Warn("demo reset: read attachments for blob cleanup failed", zap.Error(err))
		return
	}
	for _, a := range rows {
		if a.Key == "" {
			continue
		}
		if err := r.blobs.Delete(ctx, a.Key); err != nil {
			logctx.L(ctx, r.log).Warn("demo reset: delete blob failed", zap.String("key", a.Key), zap.Error(err))
		}
	}
}
