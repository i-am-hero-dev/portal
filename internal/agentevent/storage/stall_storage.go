package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

const (
	stallsCollection = "agent_stalls"
	opUnset          = "$unset"
	fieldNotify      = "notify"
	fieldClosedAt    = "closedAt"
)

var _ agentevent.StallStorage = (*StallStorage)(nil)

// StallStorage implements agentevent.StallStorage on agent_stalls and the
// sessions collection. It filters by tenant explicitly, never by ctx.
type StallStorage struct {
	stalls   *mongo.Collection
	sessions *mongo.Collection
}

// NewStallStorage creates the storage.
func NewStallStorage(session *mg.Session) *StallStorage {
	return &StallStorage{stalls: session.Collection(stallsCollection), sessions: session.Collection(sessionsCollection)}
}

// EnsureIndexes creates the unique episode key and the open-episode lookup.
func (s *StallStorage) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "lastEventAt", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{Key: fieldClosedAt, Value: 1}, {Key: "tenantID", Value: 1}}},
		// The retry sweep: open episodes by push state, oldest first.
		{Keys: bson.D{{Key: fieldNotify, Value: 1}, {Key: fieldClosedAt, Value: 1}, {Key: "nextTryAt", Value: 1}, {Key: "detectedAt", Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.stalls, idx); err != nil {
		return fmt.Errorf("ensure agent stall indexes: %w", err)
	}
	return nil
}

// SilentHolders: see the interface. Cross-tenant on purpose.
func (s *StallStorage) SilentHolders(ctx context.Context, silentBefore, since time.Time, limit int) ([]model.Session, error) {
	filter := bson.D{
		{Key: fieldTaskID, Value: bson.D{{Key: opExists, Value: true}}},
		{Key: "closed", Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: "endedAt", Value: bson.D{{Key: opExists, Value: false}}},
		{Key: "lastEventAt", Value: bson.D{{Key: "$lt", Value: silentBefore}, {Key: "$gt", Value: since}}},
	}
	cur, err := s.sessions.Find(ctx, filter, options.Find().SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find silent sessions: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode silent sessions: %w", err)
	}
	return out, nil
}

// OpenStall inserts the episode; the unique key turns a repeat into created=false,
// unless reopen opens it again.
func (s *StallStorage) OpenStall(ctx context.Context, st *model.Stall) (bool, error) {
	if st.ID.IsZero() {
		st.ID = bson.NewObjectID()
	}
	if _, err := s.stalls.InsertOne(ctx, st); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return s.reopen(ctx, st)
		}
		return false, fmt.Errorf("insert agent stall: %w", err)
	}
	return true, nil
}

func (s *StallStorage) findOpen(ctx context.Context, filter bson.D, limit int) ([]model.Stall, error) {
	filter = append(filter, bson.E{Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: false}}})
	cur, err := s.stalls.Find(ctx, filter, options.Find().SetLimit(int64(limit)).SetSort(bson.D{{Key: "detectedAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find open agent stalls: %w", err)
	}
	var out []model.Stall
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent stalls: %w", err)
	}
	return out, nil
}

// OpenStalls lists open episodes of all tenants, a page by id.
func (s *StallStorage) OpenStalls(ctx context.Context, after bson.ObjectID, limit int) ([]model.Stall, error) {
	filter := bson.D{{Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: false}}}}
	if !after.IsZero() {
		filter = append(filter, bson.E{Key: "_id", Value: bson.D{{Key: "$gt", Value: after}}})
	}
	cur, err := s.stalls.Find(ctx, filter, options.Find().SetLimit(int64(limit)).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find open agent stalls: %w", err)
	}
	var out []model.Stall
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent stalls: %w", err)
	}
	return out, nil
}

// OpenStallsOf lists open episodes of one tenant.
func (s *StallStorage) OpenStallsOf(ctx context.Context, tenantID string) ([]model.Stall, error) {
	return s.findOpen(ctx, bson.D{{Key: "tenantID", Value: tenantID}}, 200)
}

// CloseStall sets closedAt once.
func (s *StallStorage) CloseStall(ctx context.Context, id bson.ObjectID, at time.Time, why string) error {
	filter := bson.D{{Key: "_id", Value: id}, {Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: false}}}}
	set := bson.D{{Key: fieldClosedAt, Value: at}}
	if why != "" {
		set = append(set, bson.E{Key: "closedWhy", Value: why})
	}
	if _, err := s.stalls.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}}); err != nil {
		return fmt.Errorf("close agent stall: %w", err)
	}
	return nil
}

// SessionOf reads one session of the tenant.
func (s *StallStorage) SessionOf(ctx context.Context, tenantID, sessionID string) (*model.Session, error) {
	var out model.Session
	err := s.sessions.FindOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldSessionID, Value: sessionID}}).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find agent session: %w", err)
	}
	return &out, nil
}

// pendingFilter selects open episodes that need a push: no push state, or a
// "sending" claim whose run is presumed dead (older than lease, or without a
// timestamp: written by code that had no lease yet).
func pendingFilter(now time.Time, lease time.Duration) bson.D {
	return bson.D{
		{Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: false}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldNotify, Value: bson.D{{Key: opExists, Value: false}}}},
			bson.D{{Key: fieldNotify, Value: model.NotifySending}, {Key: "$or", Value: bson.A{
				bson.D{{Key: "notifyAt", Value: bson.D{{Key: opExists, Value: false}}}},
				bson.D{{Key: "notifyAt", Value: bson.D{{Key: "$lt", Value: now.Add(-lease)}}}},
			}}},
		}},
		// Backoff after failed pushes: not before nextTryAt.
		{Key: "$and", Value: bson.A{bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: "nextTryAt", Value: bson.D{{Key: opExists, Value: false}}}},
			bson.D{{Key: "nextTryAt", Value: bson.D{{Key: "$lte", Value: now}}}},
		}}}}},
	}
}

// PendingStalls: see the interface.
func (s *StallStorage) PendingStalls(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]model.Stall, error) {
	cur, err := s.stalls.Find(ctx, pendingFilter(now, lease), options.Find().SetLimit(int64(limit)).SetSort(bson.D{{Key: "nextTryAt", Value: 1}, {Key: "detectedAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find pending agent stalls: %w", err)
	}
	var out []model.Stall
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode pending agent stalls: %w", err)
	}
	return out, nil
}

// ClaimNotify takes the push claim in one atomic update on a pending open
// episode and stamps it with a fresh token. Of two runs racing for the same
// episode (or the same stale claim) only one matches.
func (s *StallStorage) ClaimNotify(ctx context.Context, id bson.ObjectID, now time.Time, lease time.Duration) (bson.ObjectID, bool, error) {
	filter := append(bson.D{{Key: "_id", Value: id}}, pendingFilter(now, lease)...)
	token := bson.NewObjectID()
	set := bson.D{{Key: fieldNotify, Value: model.NotifySending}, {Key: "notifyAt", Value: now}, {Key: "notifyToken", Value: token}}
	res, err := s.stalls.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return bson.ObjectID{}, false, fmt.Errorf("claim agent stall push: %w", err)
	}
	return token, res.ModifiedCount == 1, nil
}

// BeginDelivery moves the claim with this token to "delivering", which
// pendingFilter never matches.
func (s *StallStorage) BeginDelivery(ctx context.Context, id, token bson.ObjectID) (bool, error) {
	open := bson.E{Key: fieldClosedAt, Value: bson.D{{Key: opExists, Value: false}}}
	return s.moveClaim(ctx, append(claimFilter(id, token, model.NotifySending), open), model.NotifyDelivering)
}

// MarkNotified moves the delivery with this token to "sent".
func (s *StallStorage) MarkNotified(ctx context.Context, id, token bson.ObjectID) (bool, error) {
	return s.moveClaim(ctx, claimFilter(id, token, model.NotifyDelivering), model.NotifySent)
}

func claimFilter(id, token bson.ObjectID, state any) bson.D {
	return bson.D{{Key: "_id", Value: id}, {Key: fieldNotify, Value: state}, {Key: "notifyToken", Value: token}}
}

func (s *StallStorage) moveClaim(ctx context.Context, filter bson.D, to string) (bool, error) {
	res, err := s.stalls.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldNotify, Value: to}}}})
	if err != nil {
		return false, fmt.Errorf("mark agent stall %s: %w", to, err)
	}
	return res.ModifiedCount == 1, nil
}

// ReleaseNotify drops the "sending" claim with this token so the next run pushes again.
func (s *StallStorage) ReleaseNotify(ctx context.Context, id, token bson.ObjectID) error {
	filter := claimFilter(id, token, model.NotifySending)
	clear := bson.D{{Key: fieldNotify, Value: ""}, {Key: "notifyAt", Value: ""}, {Key: "notifyToken", Value: ""}}
	if _, err := s.stalls.UpdateOne(ctx, filter, bson.D{{Key: opUnset, Value: clear}}); err != nil {
		return fmt.Errorf("release agent stall push: %w", err)
	}
	return nil
}

// RetryNotify drops the claim with this token after a failed push and sets
// the backoff.
func (s *StallStorage) RetryNotify(ctx context.Context, id, token bson.ObjectID, nextTryAt time.Time) error {
	filter := claimFilter(id, token, bson.D{{Key: "$in", Value: bson.A{model.NotifySending, model.NotifyDelivering}}})
	upd := bson.D{
		{Key: opUnset, Value: bson.D{{Key: fieldNotify, Value: ""}, {Key: "notifyAt", Value: ""}, {Key: "notifyToken", Value: ""}}},
		{Key: "$set", Value: bson.D{{Key: "nextTryAt", Value: nextTryAt}}},
		{Key: "$inc", Value: bson.D{{Key: "attempts", Value: 1}}},
	}
	if _, err := s.stalls.UpdateOne(ctx, filter, upd); err != nil {
		return fmt.Errorf("back off agent stall push: %w", err)
	}
	return nil
}
