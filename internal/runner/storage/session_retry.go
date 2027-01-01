package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const fieldKeeperIssue = "keeperIssue"

// recoveryFence admits a retry only to a session that lost its agent and a
// message only to one that has it, in the same write that queues it.
func recoveryFence(q *proto.CommandRequest) bson.D {
	switch {
	case q.Op != proto.CommandEnqueue:
		return nil
	case q.Kind == proto.CommandRetry:
		return bson.D{{Key: fieldKeeperIssue, Value: bson.M{"$in": bson.A{model.KeeperLost, model.KeeperBlocked}}}}
	default:
		return bson.D{{Key: fieldKeeperIssue, Value: nil}}
	}
}

// keeper is the one new commands are meant for.
func (b *sessionOutbox) keeper() string {
	if b.Keeper != "" {
		return b.Keeper
	}
	return b.Items[0].Keeper
}

// admitRetry refuses a second retry while one is on its way. Whatever else is
// unfinished belonged to the lost agent and must not hold the retry up.
func (b *sessionOutbox) admitRetry(now time.Time) error {
	for i := range b.Items {
		if c := &b.Items[i]; c.Kind == proto.CommandRetry && (c.State == proto.CommandQueued || c.State == proto.CommandSending) {
			return errx.Conflict("A retry is already on its way.")
		}
	}
	b.closeItems(now)
	b.Closed = true
	return nil
}

func (b *sessionOutbox) closeItems(now time.Time) {
	for i := range b.Items {
		c := &b.Items[i]
		if c.FinishedAt != nil {
			continue
		}
		state := proto.CommandUncertain
		if c.State == proto.CommandQueued {
			state = proto.CommandCancelled
		}
		finishCommand(c, now, state)
	}
}

// resume reopens the outbox for the keeper a retry started. Repeating it after
// a lost reply changes nothing.
func (b *sessionOutbox) resume(q *proto.CommandRequest, reply proto.CommandReply, changed bool, now time.Time) (proto.CommandReply, bool, error) {
	c := reply.Command
	if c == nil || c.Kind != proto.CommandRetry {
		return proto.CommandReply{}, false, runner.ErrRunNotFound
	}
	switch c.State {
	case proto.CommandSending:
		c.State, c.DeliveredAt, c.Keeper = proto.CommandDelivered, &now, q.Keeper
		b.Keeper, b.Closed, b.resumed = q.Keeper, false, true
		return reply, true, nil
	case proto.CommandDelivered, proto.CommandExecuted:
		return reply, changed, nil
	}
	return reply, false, errx.Conflict("retry already settled")
}

// SentCommands returns what people sent to this session, and the turns it got
// for a changed goal, oldest first. open is false until the runner has opened
// the command list: before that the session takes no messages.
func (s *SessionStore) SentCommands(ctx context.Context, r *model.Run) (sent []proto.SessionCommand, open bool, err error) {
	var doc struct {
		Box sessionOutbox `bson:"sessionCommands"`
	}
	err = s.runs.FindOne(ctx, bson.D{{Key: "_id", Value: r.ID}, {Key: "tenantID", Value: r.TenantID}},
		options.FindOne().SetProjection(bson.M{"sessionCommands": 1})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, false, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, false, fmt.Errorf("read sent commands: %w", err)
	}
	now := utc.Now()
	for i := range doc.Box.Items {
		c := doc.Box.Items[i]
		if c.Kind != proto.CommandSteer && c.Kind != proto.CommandRetry && c.Kind != proto.CommandGoalTurn {
			continue
		}
		// A runner that never came back leaves it queued on disk.
		if c.State == proto.CommandQueued && !now.Before(c.Expires) {
			c.State = proto.CommandExpired
		}
		sent = append(sent, c)
	}
	return sent, len(doc.Box.Items) > 0, nil
}
