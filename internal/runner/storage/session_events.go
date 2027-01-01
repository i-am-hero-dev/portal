package storage

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const sessionRunField = "runID"
const fieldSessionConfirmed = "confirmed"

// SessionStore publishes immutable batches on standalone MongoDB. A run is
// the stable session identity across runner restarts and keeper rotations.
type SessionStore struct {
	coll *mongo.Collection
	runs *mongo.Collection
}

// NewSessionStore shares the hub's database connection.
func NewSessionStore(s *mg.Session) *SessionStore {
	return &SessionStore{coll: s.Collection("runner_session_events"), runs: s.Collection("agent_runs")}
}

// EnsureIndexes enforces identity across batches and supports a top-one cursor lookup.
func (s *SessionStore) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "runID", Value: 1}, {Key: "keys", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "runID", Value: 1}, {Key: fieldSessionConfirmed, Value: -1}}},
		// The approval card looks its request up by id, whatever the log's length.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "runID", Value: 1}, {Key: fieldEventRequest, Value: 1}}, Options: options.Index().SetPartialFilterExpression(bson.M{fieldEventRequest: bson.M{opExists: true}})},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	if err != nil {
		return fmt.Errorf("index session events: %w", err)
	}
	_, err = mg.EnsureIndexes(ctx, s.runs, []mongo.IndexModel{
		{Keys: bson.D{{Key: "live", Value: 1}, {Key: fieldKeeperIssue, Value: 1}}},
		{Keys: bson.D{{Key: "live", Value: 1}, {Key: "hosted.episode", Value: 1}}},
		{Keys: bson.D{{Key: "live", Value: 1}, {Key: model.StopFailuresField, Value: 1}}},
		{Keys: bson.D{{Key: "live", Value: 1}, {Key: model.TaskStopAtField, Value: 1}}},
		{Keys: bson.D{{Key: model.KeeperNoticeField, Value: 1}}, Options: options.Index().SetSparse(true)},
		{Keys: bson.D{{Key: "pendingEvents._id", Value: 1}}, Options: options.Index().SetSparse(true)},
	})
	return err
}

// A single bounded outbox slot makes acceptance conditional on the actual
// lease write fence. No growing array on the run and no multi-document
// transaction. Only the immutable collection is visible to readers.
type sessionBatch struct {
	prior     model.HostedState
	ID        bson.ObjectID        `bson:"_id"`
	Tenant    string               `bson:"tenantID"`
	Run       bson.ObjectID        `bson:"runID"`
	Epoch     int64                `bson:"leaseEpoch"`
	Keys      []string             `bson:"keys"`
	Events    []model.SessionEvent `bson:"events"`
	Positions []int64              `bson:"positions,omitempty"`
	Gap       bool                 `bson:"gap,omitempty"`
	First     int64                `bson:"first,omitempty"`
	Confirmed int64                `bson:"confirmed"`
	Expires   time.Time            `bson:"expiresAt"`
}

// Publish helps finish an interrupted publication before accepting another.
// A lost ACK can leave the slot populated, but its keys cannot be inserted twice.
func (s *SessionStore) Publish(ctx context.Context, run *model.Run, rows []model.SessionEvent, span model.SessionRange) (proto.SessionAck, error) {
	var ack proto.SessionAck
	epoch, _ := proto.LeaseEpoch(ctx)
	if epoch <= 0 {
		return ack, runner.ErrStaleEpoch
	}
	last := span.Last
	batch := sessionBatch{ID: bson.NewObjectID(), Tenant: run.TenantID, Run: run.ID, Epoch: epoch, Events: rows, Confirmed: last, Expires: utc.Now().Add(event.RawRetention)}
	batch.First, batch.Positions = span.First, span.Positions
	batch.Keys = []string{"c:" + strconv.FormatInt(last, 10)}
	for _, row := range rows {
		batch.Keys = append(batch.Keys, row.Key)
	}
	for {
		current, err := s.accept(ctx, run, &batch)
		if err != nil {
			return ack, err
		}
		if err = s.flush(ctx, current); err != nil {
			return ack, err
		}
		if current.ID == batch.ID {
			break
		}
	}
	opts := options.FindOne().SetSort(bson.D{{Key: fieldSessionConfirmed, Value: -1}}).SetProjection(bson.M{fieldSessionConfirmed: 1, "_id": 0})
	if err := s.coll.FindOne(ctx, bson.M{"tenantID": run.TenantID, sessionRunField: run.ID}, opts).Decode(&ack); err != nil {
		return ack, fmt.Errorf("read session confirmation: %w", err)
	}
	return ack, nil
}

// accept is the serialization point against heartbeat expiry. A literal
// prevents event text starting with '$' from becoming a pipeline expression.
func (s *SessionStore) accept(ctx context.Context, run *model.Run, b *sessionBatch) (*sessionBatch, error) {
	filter := sessionFence(ctx, run)
	update := mongo.Pipeline{{{Key: "$set", Value: bson.M{"pendingEvents": bson.M{"$ifNull": bson.A{"$pendingEvents", bson.M{"$literal": b}}}}}}}
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(bson.M{"pendingEvents": 1, "hosted": 1})
	var slot sessionSlot
	err := s.runs.FindOneAndUpdate(ctx, filter, update, opts).Decode(&slot)
	if errors.Is(err, mongo.ErrNoDocuments) {
		fresh, getErr := (&RunStorage{coll: s.runs}).Get(ctx, run.TenantID, run.ID)
		if getErr != nil {
			return nil, getErr
		}
		if fenceErr := runner.CheckLease(ctx, fresh); fenceErr != nil {
			return nil, fenceErr
		}
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("accept session batch: %w", err)
	}
	slot.Batch.prior = slot.Hosted
	return &slot.Batch, nil
}

// flush clears only this slot, even if another request already helped drain
// it. A crash after insertion leaves the same idempotent operation to retry.
func (s *SessionStore) flush(ctx context.Context, b *sessionBatch) error {
	if utc.Now().Before(b.Expires) {
		if err := s.insert(ctx, b); err != nil {
			return err
		}
	} else {
		b.Events = nil
	}
	update := bson.M{opUnset: bson.M{"pendingEvents": ""}, "$max": bson.M{"sessionHigh": b.Confirmed}}
	if len(b.Events) > 0 {
		for _, row := range b.Events {
			b.prior.Apply(row, b.ID.Timestamp())
		}
		b.prior.CostStored(b.ID.Timestamp(), utc.Now())
		update["$set"] = bson.M{"hosted": b.prior}
	}
	if b.First > 0 {
		update["$min"] = bson.M{"sessionLow": b.First}
	}
	_, err := s.runs.UpdateOne(ctx, bson.M{"tenantID": b.Tenant, "_id": b.Run, "pendingEvents._id": b.ID}, update)
	if err != nil {
		return fmt.Errorf("clear published batch: %w", err)
	}
	return nil
}

// insert publishes payload and cursor in one write. The confirmed cursor
// is the maximum, never the last insertion by wall clock. A cursor key lets
// an all-replayed batch advance the host offset without repeating a payload.
func (s *SessionStore) insert(ctx context.Context, b *sessionBatch) error {
	for len(b.Keys) > 0 {
		_, err := s.coll.InsertOne(ctx, b)
		if err == nil {
			return nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return fmt.Errorf("publish session batch: %w", err)
		}
		var existing []string
		err = s.coll.Distinct(ctx, "keys", bson.M{"tenantID": b.Tenant, sessionRunField: b.Run, "keys": bson.M{"$in": b.Keys}}).Decode(&existing)
		if err != nil {
			return fmt.Errorf("lookup session replay: %w", err)
		}
		// A helper or a pre-crash writer may already have published this slot.
		// Fold only the rows actually inserted, never replayed journal keys.
		var saved sessionBatch
		err = s.coll.FindOne(ctx, bson.M{"_id": b.ID, "tenantID": b.Tenant, sessionRunField: b.Run, fieldSessionConfirmed: b.Confirmed}).Decode(&saved)
		if err == nil {
			b.Events = saved.Events
			return nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("recover published slot: %w", err)
		}
		seen := make(map[string]bool, len(existing))
		for _, key := range existing {
			seen[key] = true
		}
		pending := b.Keys[:0]
		for _, key := range b.Keys {
			if !seen[key] {
				pending = append(pending, key)
			}
		}
		if len(pending) == len(b.Keys) {
			return errors.New("session collision without matching keys")
		}
		if len(pending) == 0 {
			b.Events = nil
			return nil
		}
		b.Keys = pending
		fresh := b.Events[:0]
		for _, row := range b.Events {
			if !seen[row.Key] {
				fresh = append(fresh, row)
			}
		}
		b.Events = fresh
	}
	return nil
}

type sessionSlot struct {
	Hosted model.HostedState `bson:"hosted"`
	Batch  sessionBatch      `bson:"pendingEvents"`
}

// Recover drains accepted batches after a hub crash, including sessions whose
// runner never reconnects. Only runs with a pending slot enter the sparse index.
func (s *SessionStore) Recover(ctx context.Context, log *zap.Logger) (result error) {
	cur, err := s.runs.Find(ctx, bson.M{"pendingEvents._id": bson.M{opExists: true}}, options.Find().SetProjection(bson.M{"pendingEvents": 1, "hosted": 1}))
	if err != nil {
		return fmt.Errorf("find pending event batches: %w", err)
	}
	defer func() { result = errors.Join(result, cur.Close(ctx)) }()
	for cur.Next(ctx) {
		var slot sessionSlot
		if err = cur.Decode(&slot); err != nil {
			logctx.L(ctx, log).Warn("cannot decode pending session batch", zap.String("runID", cur.Current.Lookup("_id").String()), zap.Error(err))
			continue
		}
		slot.Batch.prior = slot.Hosted
		if err = s.flush(ctx, &slot.Batch); err != nil {
			logctx.L(ctx, log).Warn("cannot publish pending session batch", zap.String("runID", slot.Batch.Run.Hex()), zap.String("batchID", slot.Batch.ID.Hex()), zap.Error(err))
		}
	}
	return cur.Err()
}

func sessionFence(ctx context.Context, run *model.Run) bson.D {
	return writeFence(ctx, bson.D{{Key: "_id", Value: run.ID}, {Key: "tenantID", Value: run.TenantID}, {Key: sessionRunnerField, Value: run.RunnerID}, {Key: "live", Value: true}})
}
