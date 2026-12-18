package page

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Publishing takes one lock per account around "check the caps, insert the
// record". Without it two uploads that each fit alone both read the same
// stored pages, both pass, and the account ends up past its storage cap and
// its page caps. The lock is a document with a unique tenant key: inserting it
// is the atomic step MongoDB gives us, so no counter can drift.
//
// The lock is leased, not owned for ever: a hub that dies while holding it
// must not block the account. A lease can therefore run out under a holder
// that is merely slow. Every acquisition writes a new token, and the holder
// checks after its insert that the lock still holds its token and has not
// expired; if not, it takes its record back out and refuses the upload. A
// holder that lost its lease thus never leaves a page behind that a second
// holder did not count. Only the short part (counts and insert) runs under the
// lock; the page bytes are stored before it is taken.
const (
	// lockLease is how long a holder may keep the lock; the work under it is
	// a few database calls.
	lockLease = 30 * time.Second
	// lockWait is how long an upload waits for the account's other upload.
	lockWait = 20 * time.Second
	// lockPoll is the pause between attempts.
	lockPoll = 20 * time.Millisecond
)

type uploadLock struct {
	TenantID  string        `bson:"tenantID"`
	Token     bson.ObjectID `bson:"token"`
	ExpiresAt time.Time     `bson:"expiresAt"`
}

func (s *Service) locks() *mongo.Collection {
	return s.coll.Database().Collection("pageLocks")
}

func (s *Service) leaseFor() time.Duration {
	if s.lease > 0 {
		return s.lease
	}
	return lockLease
}

func (s *Service) ensureLockIndexes(ctx context.Context) error {
	for _, m := range []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}}, Options: options.Index().SetUnique(true)},
		// Expired locks are also cleaned up by MongoDB; stealing one does not
		// wait for that.
		{Keys: bson.D{{Key: fieldExpiresAt, Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	} {
		if _, err := s.locks().Indexes().CreateOne(ctx, m); err != nil {
			return fmt.Errorf("page lock indexes: %w", err)
		}
	}
	return nil
}

// lock waits for the account's publishing lock. It returns the holder's token
// and the function that gives the lock back; the caller must call it when the
// upload ends, whether it worked or not.
func (s *Service) lock(ctx context.Context, tenantID string) (token bson.ObjectID, unlock func(), err error) {
	deadline := utc.Now().Add(lockWait)
	token = bson.NewObjectID()
	unlock = func() {
		// A fresh short context: the request's may already be cancelled, and a
		// lock left behind blocks the account until its lease ends. Only the
		// holder's own token is deleted, never a successor's.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		// On failure the lease removes it; nothing more to do here.
		_, _ = s.locks().DeleteOne(uctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "token", Value: token}}) //nolint:errcheck // expires by lease
	}
	for {
		now := utc.Now()
		_, err := s.locks().InsertOne(ctx, uploadLock{TenantID: tenantID, Token: token, ExpiresAt: now.Add(s.leaseFor())})
		if err == nil {
			return token, unlock, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return bson.ObjectID{}, nil, fmt.Errorf("lock publishing: %w", err)
		}
		// Taken: if its lease has run out, take it over with a new token (one
		// atomic update, so only one waiter wins).
		res := s.locks().FindOneAndUpdate(ctx,
			bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldExpiresAt, Value: bson.D{{Key: "$lt", Value: now}}}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "token", Value: token}, {Key: fieldExpiresAt, Value: now.Add(s.leaseFor())}}}})
		switch rerr := res.Err(); {
		case rerr == nil:
			return token, unlock, nil
		case !errors.Is(rerr, mongo.ErrNoDocuments):
			return bson.ObjectID{}, nil, fmt.Errorf("take over publishing lock: %w", rerr)
		}
		if utc.Now().After(deadline) {
			return bson.ObjectID{}, nil, errx.Conflict("another upload of this account is still running; try again in a moment")
		}
		select {
		case <-ctx.Done():
			return bson.ObjectID{}, nil, fmt.Errorf("lock publishing: %w", ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}

// holds says whether the lock of the tenant still carries token and has not
// run out: the fence checked after the insert.
func (s *Service) holds(ctx context.Context, tenantID string, token bson.ObjectID) (bool, error) {
	n, err := s.locks().CountDocuments(ctx, bson.D{
		{Key: "tenantID", Value: tenantID}, {Key: "token", Value: token}, {Key: fieldExpiresAt, Value: bson.D{{Key: "$gt", Value: utc.Now()}}},
	})
	if err != nil {
		return false, fmt.Errorf("check publishing lock: %w", err)
	}
	return n == 1, nil
}
