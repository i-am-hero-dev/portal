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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// fieldSessionID is the session a direct message is for.
const fieldSessionID = "sessionID"

// taskOrOwn matches the messages of tasks, which are shared, and those of the
// person's own sessions.
func taskOrOwn(ctx context.Context) bson.E {
	return bson.E{Key: "$or", Value: bson.A{
		// A message to an orchestrator has no session and still is one person's.
		bson.D{{Key: fieldSessionID, Value: bson.D{{Key: opExists, Value: false}}}, {Key: "ownerID", Value: bson.D{{Key: opExists, Value: false}}}},
		bson.D{mg.OwnerMatch(tenant.MustGet(ctx), mg.OwnerOf(ctx))},
	}}
}

// FindMessage loads one message by id; errx.NotFound when there is none (also
// for another tenant's id and for a message of another member's session).
func (s *Mongo) FindMessage(ctx context.Context, id bson.ObjectID) (*agentmsg.Message, error) {
	var m agentmsg.Message
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, taskOrOwn(ctx)})).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("message not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find message: %w", err)
	}
	return &m, nil
}

// CountForwards counts answers forwarded from one session to another since
// a time: the per-pair limit of session-to-session conversations.
func (s *Mongo) CountForwards(ctx context.Context, toSession, fromSession string, since time.Time) (int64, error) {
	n, err := s.coll.CountDocuments(ctx, mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: toSession},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$gte", Value: since}}},
		{Key: "fromSession", Value: fromSession},
		{Key: "isAnswer", Value: true},
	}))
	if err != nil {
		return 0, fmt.Errorf("count forwards: %w", err)
	}
	return n, nil
}

// AnswersTo returns the session answers tied to one message (the owner's
// copy, kind reply, with replyTo = its id), oldest first, so the sender can
// check what came back. The forwarded copy of the same answer is left out.
func (s *Mongo) AnswersTo(ctx context.Context, messageID string, limit int) ([]agentmsg.Message, error) {
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}}).SetLimit(int64(limit))
	filter := bson.D{{Key: "replyTo", Value: messageID}, {Key: "kind", Value: agentmsg.KindReply}}
	cur, err := s.coll.Find(ctx, mg.MustWithOwner(ctx, filter), opts)
	if err != nil {
		return nil, fmt.Errorf("find answers: %w", err)
	}
	var out []agentmsg.Message
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode answers: %w", err)
	}
	return out, nil
}

// LinkReply sets replyTo on a stored answer of the caller's tenant.
func (s *Mongo) LinkReply(ctx context.Context, id bson.ObjectID, replyTo string) error {
	_, err := s.coll.UpdateOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: id}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "replyTo", Value: replyTo}}}})
	if err != nil {
		return fmt.Errorf("link reply: %w", err)
	}
	return nil
}

// FindByReplyID loads the answer stored by the session under a client-made
// reply id; errx.NotFound when there is none.
func (s *Mongo) FindByReplyID(ctx context.Context, sessionID, replyID string) (*agentmsg.Message, error) {
	var m agentmsg.Message
	err := s.coll.FindOne(ctx, mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID}, {Key: "replyID", Value: replyID},
	})).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("reply not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find reply by id: %w", err)
	}
	return &m, nil
}
