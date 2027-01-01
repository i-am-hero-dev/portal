package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// notTaken matches the direct message as long as no session got it.
func notTaken(id bson.ObjectID) bson.D {
	open := bson.D{{Key: "_id", Value: id}, {Key: "kind", Value: agentmsg.KindDirect}}
	for _, taken := range []string{"deliveredAt", "uncertainAt", "seenAt", fieldAckAt} {
		open = append(open, bson.E{Key: taken, Value: bson.D{{Key: opExists, Value: false}}})
	}
	return open
}

// Recall implements agentmsg.Storage. One write: from then on no lease and no pull takes the
// message. The record stays, so that a repeat of the send finds its id taken.
func (s *Mongo) Recall(ctx context.Context, id bson.ObjectID, now time.Time) (bool, error) {
	mark := bson.D{{Key: "$set", Value: bson.D{{Key: fieldRecalledAt, Value: now}}}}
	var m agentmsg.Message
	err := s.coll.FindOneAndUpdate(ctx, mg.MustWithTenant(ctx, notTaken(id)), mark).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mark message as recalled: %w", err)
	}
	return m.LeaseUntil == nil || !m.LeaseUntil.After(now), nil
}

// Bar implements agentmsg.Storage, for the id of an assignment's message. The unique _id decides
// between it and the store of the message.
func (s *Mongo) Bar(ctx context.Context, id bson.ObjectID, sessionID string, now time.Time) (*agentmsg.Message, error) {
	bar := &agentmsg.Message{
		ID: id, TenantID: tenant.MustGet(ctx), SessionID: sessionID, OwnerID: mg.OwnerOf(ctx), Kind: agentmsg.KindDirect,
		Barrier: true, RecalledAt: &now, CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	}
	// An id that no sender can store gets no record. A store that passed its look before the
	// deadline has an earlier CreatedAt: DirectTTL later it is too old for anyone to get.
	over := !now.Before(id.Timestamp().Add(model.MaxAssignmentTTL + agentmsg.DirectTTL))
	if !over {
		_, err := s.coll.InsertOne(ctx, bar)
		if err == nil {
			return bar, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return nil, fmt.Errorf("bar message id: %w", err)
		}
	}
	// Whoever's it is: the answer is about its delivery, not its text.
	var m agentmsg.Message
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}})).Decode(&m)
	if over && errors.Is(err, mongo.ErrNoDocuments) {
		return bar, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the message of a taken id: %w", err)
	}
	return &m, nil
}

// listed keeps out what was taken back before anybody got it: a list shows no such record.
func listed() bson.E {
	never := bson.D{{Key: fieldRecalledAt, Value: bson.D{{Key: opExists, Value: true}}}}
	for _, got := range []string{"deliveredAt", "uncertainAt", "seenAt"} {
		never = append(never, bson.E{Key: got, Value: bson.D{{Key: opExists, Value: false}}})
	}
	return bson.E{Key: "$nor", Value: bson.A{never}}
}

// GiveBack implements agentmsg.Storage.
func (s *Mongo) GiveBack(ctx context.Context, m *agentmsg.Message, recalled bool, now time.Time) error {
	var delivered, leased, owner any // nil matches a missing field
	if m.DeliveredAt != nil {
		delivered = *m.DeliveredAt
	}
	if m.LeaseUntil != nil {
		leased = *m.LeaseUntil
	}
	if m.LeaseOwner != "" {
		owner = m.LeaseOwner
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: m.ID}, {Key: "kind", Value: agentmsg.KindDirect}, {Key: "seenAt", Value: nil}, {Key: "uncertainAt", Value: nil},
		{Key: "deliveredAt", Value: delivered}, {Key: "leaseUntil", Value: leased}, {Key: "leaseOwner", Value: owner},
	})
	update := bson.D{{Key: "$unset", Value: bson.D{
		{Key: "deliveredAt", Value: ""}, {Key: "deliveredVia", Value: ""}, {Key: fieldAckAt, Value: ""},
		{Key: "leaseUntil", Value: ""}, {Key: "leaseOwner", Value: ""}, {Key: "leaseSession", Value: ""},
	}}}
	if recalled {
		update = append(update, bson.E{Key: "$set", Value: bson.D{{Key: fieldRecalledAt, Value: now}}})
	}
	if _, err := s.coll.UpdateOne(ctx, filter, update); err != nil {
		return fmt.Errorf("give message back: %w", err)
	}
	return nil
}
