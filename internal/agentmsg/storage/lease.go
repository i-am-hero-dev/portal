package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Settle records a runner's outcome for one message it leased. It reports
// false when the message is not (or no longer) this owner's: another
// consumer took it after the lease ran out, or the id is unknown in this
// tenant. Repeating an outcome that was already applied reports true and
// changes nothing.
func (s *Mongo) Settle(ctx context.Context, owner string, id bson.ObjectID, outcome string, at time.Time) (bool, error) {
	mine := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "leaseOwner", Value: owner}})
	open := append(bson.D{}, mine...)
	open = append(open,
		bson.E{Key: fieldAckAt, Value: bson.D{{Key: opExists, Value: false}}},
		bson.E{Key: "uncertainAt", Value: bson.D{{Key: opExists, Value: false}}},
	)
	var upd bson.D
	switch outcome {
	case agentmsg.OutcomeDelivered:
		upd = bson.D{
			{Key: "$set", Value: bson.D{{Key: "deliveredAt", Value: at}, {Key: "deliveredVia", Value: agentmsg.ViaRunner}, {Key: fieldAckAt, Value: at}}},
			{Key: "$unset", Value: bson.D{{Key: "leaseUntil", Value: ""}}},
		}
	case agentmsg.OutcomeUncertain:
		upd = bson.D{
			{Key: "$set", Value: bson.D{{Key: "uncertainAt", Value: at}}},
			{Key: "$unset", Value: bson.D{{Key: "leaseUntil", Value: ""}}},
		}
	case agentmsg.OutcomeFailed:
		// Back to the queue at once: nothing reached the session.
		upd = bson.D{{Key: "$unset", Value: bson.D{{Key: "leaseUntil", Value: ""}, {Key: "leaseOwner", Value: ""}}}}
	default:
		return false, fmt.Errorf("settle agent message: unknown outcome %q", outcome)
	}
	res, err := s.coll.UpdateOne(ctx, open, upd)
	if err != nil {
		return false, fmt.Errorf("settle agent message: %w", err)
	}
	if res.ModifiedCount == 1 {
		return true, nil
	}
	if outcome == agentmsg.OutcomeFailed {
		// A failed message drops its owner, so a repeat cannot be told from
		// an id this runner never held: both answer false, and the runner
		// has nothing more to do for either.
		return false, nil
	}
	return s.alreadySettled(ctx, mine, outcome)
}

// alreadySettled tells a repeated result (same owner, same outcome already
// stored) from a message this owner no longer holds.
func (s *Mongo) alreadySettled(ctx context.Context, mine bson.D, outcome string) (bool, error) {
	var field string
	switch outcome {
	case agentmsg.OutcomeDelivered:
		field = fieldAckAt
	case agentmsg.OutcomeUncertain:
		field = "uncertainAt"
	default:
		return false, nil
	}
	filter := append(append(bson.D{}, mine...), bson.E{Key: field, Value: bson.D{{Key: opExists, Value: true}}})
	n, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return false, fmt.Errorf("check settled agent message: %w", err)
	}
	return n == 1, nil
}

// DirectOf implements agentmsg.Storage.
func (s *Mongo) DirectOf(ctx context.Context, sessionID string, ids []bson.ObjectID) ([]bson.ObjectID, error) {
	found, err := s.find(ctx, mg.MustWithOwner(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}, {Key: fieldSessionID, Value: sessionID},
	}), options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	own := make([]bson.ObjectID, len(found))
	for i := range found {
		own[i] = found[i].ID
	}
	return own, nil
}

// MarkSeen sets seenAt on the given messages of the session that are not
// seen yet. A message counts as the session's when it was sent to it (direct)
// and belongs to the caller's person, or when it is a task's message leased for
// it; any other id is left alone.
func (s *Mongo) MarkSeen(ctx context.Context, sessionID string, ids []bson.ObjectID, at time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: "seenAt", Value: bson.D{{Key: opExists, Value: false}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldSessionID, Value: sessionID}, mg.OwnerMatch(tenant.MustGet(ctx), mg.OwnerOf(ctx))},
			bson.D{{Key: "leaseSession", Value: sessionID}, {Key: fieldSessionID, Value: nil}},
		}},
	})
	res, err := s.coll.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "seenAt", Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("mark agent messages seen: %w", err)
	}
	return res.ModifiedCount, nil
}
