package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/mg"
)

// SetMembership stores a join or a leave: one record per session and room,
// the last word wins.
func (s *Mongo) SetMembership(ctx context.Context, room, session string, joined bool, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: session}, {Key: "room", Value: room}})
	upd := bson.D{{Key: "$set", Value: bson.D{{Key: "joined", Value: joined}, {Key: "at", Value: at}}}}
	if _, err := s.members.UpdateOne(ctx, filter, upd, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("set room membership: %w", err)
	}
	return nil
}

// RoomMemberships lists the joins and leaves of a room.
func (s *Mongo) RoomMemberships(ctx context.Context, room string) ([]model.Membership, error) {
	return s.memberships(ctx, bson.D{{Key: "room", Value: room}})
}

// SessionMemberships lists the joins and leaves of a session.
func (s *Mongo) SessionMemberships(ctx context.Context, session string) ([]model.Membership, error) {
	return s.memberships(ctx, bson.D{{Key: fieldSession, Value: session}})
}

func (s *Mongo) memberships(ctx context.Context, filter bson.D) ([]model.Membership, error) {
	cur, err := s.members.Find(ctx, mg.MustWithTenant(ctx, filter))
	if err != nil {
		return nil, fmt.Errorf("find room memberships: %w", err)
	}
	out := []model.Membership{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode room memberships: %w", err)
	}
	return out, nil
}

// TakeNotice is an atomic "one per window": the upsert matches only when the
// stored time is older than the window, so a recent record makes it try an
// insert, which the unique (tenant, session, room) index refuses. Two
// concurrent posts therefore cannot both get the slot.
func (s *Mongo) TakeNotice(ctx context.Context, session, room string, now time.Time, window time.Duration) (bool, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSession, Value: session}, {Key: "room", Value: room},
		{Key: "at", Value: bson.D{{Key: "$lte", Value: now.Add(-window)}}},
	})
	upd := bson.D{{Key: "$set", Value: bson.D{{Key: "at", Value: now}}}}
	_, err := s.notices.UpdateOne(ctx, filter, upd, options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("take room notice: %w", err)
	}
	return true, nil
}

// ensureMemberIndexes: one membership and one notice record per session and
// room (the notice throttle relies on the unique key), and a room's members.
func (s *Mongo) ensureMemberIndexes(ctx context.Context) error {
	unique := options.Index().SetUnique(true)
	if _, err := mg.EnsureIndexes(ctx, s.members, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSession, Value: 1}, {Key: "room", Value: 1}}, Options: unique},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "room", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("ensure room member indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.notices, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSession, Value: 1}, {Key: "room", Value: 1}}, Options: unique},
		// A record older than the throttle window has no effect; drop it.
		{Keys: bson.D{{Key: "at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(3600)},
	}); err != nil {
		return fmt.Errorf("ensure room notice indexes: %w", err)
	}
	return nil
}
