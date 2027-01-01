// Package storage keeps agent inbox messages in MongoDB (agent_messages).
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ agentmsg.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of the inbox.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo { return &Mongo{coll: ses.Collection("agent_messages")} }

// EnsureIndexes: pending messages of a task, and the 30-day TTL.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: fieldAckAt, Value: 1}, {Key: fieldCreatedAt, Value: 1}}},
		// Direct messages of a session (sparse: task messages have no sessionID).
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "sessionID", Value: 1}, {Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}},
			Options: options.Index().SetSparse(true),
		},
		{Keys: bson.D{{Key: "expireAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
		// Answers to one message (sparse: only forwarded answers have it).
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "replyTo", Value: 1}},
			Options: options.Index().SetSparse(true),
		},
		// Messages to an orchestrator (partial: nothing else has a project).
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: fieldCreatedAt, Value: 1}},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: "projectID", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		// The tries of a step (partial: only hand-outs have one).
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "step", Value: 1}},
			Options: options.Index().SetPartialFilterExpression(bson.D{{Key: "step", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		// One answer per client-made reply id and session: a retried post
		// finds the stored one. A partial filter, not sparse: tenantID and
		// sessionID exist on every message, so a sparse compound index would
		// put messages without a replyID in and make them collide.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "replyID", Value: 1}},
			Options: options.Index().SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "replyID", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure agent message indexes: %w", err)
	}
	// The direct-message index gained _id (the history sort breaks ties by
	// it); the old one without it is now covered.
	return mg.DropIndex(ctx, s.coll, "tenantID_1_sessionID_1_createdAt_-1")
}

// Insert stores a message; one for a session becomes the caller's own (a
// session is only written to by its person).
// An answer stored under a reply id (agentmsg.WithReplyID) carries it; a
// second one with the same id returns agentmsg.ErrDuplicateReply.
func (s *Mongo) Insert(ctx context.Context, m *agentmsg.Message) error {
	if id := agentmsg.ReplyIDFrom(ctx); id != "" && m.Kind == agentmsg.KindReply {
		m.ReplyID = id
	}
	m.Settles = m.Kind == agentmsg.KindDirect && agentmsg.SettlesFrom(ctx)
	m.Step = agentmsg.StepFrom(ctx)
	if m.SessionID != "" || m.Kind == agentmsg.KindOrchestrator {
		m.OwnerID = mg.OwnerOf(ctx)
	}
	// Looked at here, right before the write: the sender may have waited long since it began.
	if at, ok := agentmsg.StoreBeforeFrom(ctx); ok && !utc.Now().Before(at) {
		return agentmsg.ErrSendTooLate
	}
	if _, err := s.coll.InsertOne(ctx, m); err != nil {
		if m.ReplyID != "" && mongo.IsDuplicateKeyError(err) {
			return agentmsg.ErrDuplicateReply
		}
		if m.Kind == agentmsg.KindDirect && mongo.IsDuplicateKeyError(err) {
			if saved, readErr := s.FindDirect(ctx, m.ID, m.SessionID, m.Text, m.By); readErr == nil && saved != nil {
				*m = *saved
				return nil
			}
		}
		return fmt.Errorf("insert agent message: %w", err)
	}
	return nil
}

// FindDirect recovers a committed direct-message delivery after a lost receipt.
func (s *Mongo) FindDirect(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*agentmsg.Message, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldSessionID, Value: sessionID}, {Key: "kind", Value: agentmsg.KindDirect}, {Key: "text", Value: text}, {Key: "by", Value: by},
		{Key: fieldRecalledAt, Value: nil}}) // one that was taken back is not stored: its send fails
	var saved agentmsg.Message
	err := s.coll.FindOne(ctx, filter).Decode(&saved)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read direct message receipt: %w", err)
	}
	return &saved, nil
}

func pendingFilter(ctx context.Context, taskIDs []bson.ObjectID) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}},
		{Key: fieldAckAt, Value: bson.D{{Key: opExists, Value: false}}},
	}, notHeld(utc.Now())...))
}

// notHeld keeps out messages a runner holds right now or left uncertain:
// the older pull channels (hook, MCP channel) read the same queue, and
// handing them such a message would write it into the session twice.
func notHeld(now time.Time) bson.D {
	return bson.D{
		{Key: "uncertainAt", Value: bson.D{{Key: opExists, Value: false}}},
		{Key: "recalledAt", Value: bson.D{{Key: opExists, Value: false}}},
		notLeased(now),
	}
}

// notLeased: no runner is writing it now. The lease of one that died ends.
func notLeased(now time.Time) bson.E {
	return bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: "leaseUntil", Value: bson.D{{Key: opExists, Value: false}}}},
		bson.D{{Key: "leaseUntil", Value: bson.D{{Key: "$lte", Value: now}}}},
	}}
}

// Pending returns unacked messages of the tasks, oldest first.
func (s *Mongo) Pending(ctx context.Context, taskIDs []bson.ObjectID, limit int) ([]agentmsg.Message, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}}).SetLimit(int64(limit))
	cur, err := s.coll.Find(ctx, pendingFilter(ctx, taskIDs), opts)
	if err != nil {
		return nil, fmt.Errorf("find agent messages: %w", err)
	}
	var out []agentmsg.Message
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent messages: %w", err)
	}
	return out, nil
}

// MarkDelivered records the first channel that handed the messages over.
func (s *Mongo) MarkDelivered(ctx context.Context, ids []bson.ObjectID, via string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: "deliveredAt", Value: bson.D{{Key: opExists, Value: false}}},
	})
	upd := bson.D{{Key: "$set", Value: bson.D{{Key: "deliveredAt", Value: at}, {Key: "deliveredVia", Value: via}}}}
	if _, err := s.coll.UpdateMany(ctx, filter, upd); err != nil {
		return fmt.Errorf("mark agent messages delivered: %w", err)
	}
	return nil
}

// Ack acks pending messages of the tasks; with ids only those.
func (s *Mongo) Ack(ctx context.Context, taskIDs, ids []bson.ObjectID, at time.Time) (int64, error) {
	if len(taskIDs) == 0 {
		return 0, nil
	}
	filter := pendingFilter(ctx, taskIDs)
	if len(ids) > 0 {
		filter = append(filter, bson.E{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}})
	}
	res, err := s.coll.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldAckAt, Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("ack agent messages: %w", err)
	}
	return res.ModifiedCount, nil
}

// Field and operator names used in several filters.
const (
	opExists       = "$exists"
	fieldAckAt     = "ackAt"
	fieldCreatedAt = "createdAt"

	fieldRecalledAt = "recalledAt"
)
