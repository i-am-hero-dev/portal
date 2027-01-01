// Package storage keeps room lines in MongoDB (room_lines).
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// BSON names used by several queries.
const (
	fieldCreatedAt = "createdAt" // Line.CreatedAt
	fieldSession   = "session"   // the session id of cursors, memberships and notices
)

var _ room.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of room lines.
type Mongo struct {
	coll  *mongo.Collection
	reads *mongo.Collection // room_reads: each session's read position per room
	// members holds joins and leaves (room_members); notices holds when a
	// session was last notified by a room (room_notices).
	members *mongo.Collection
	notices *mongo.Collection
}

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo {
	return &Mongo{coll: ses.Collection("room_lines"), reads: ses.Collection("room_reads"),
		members: ses.Collection("room_members"), notices: ses.Collection("room_notices")}
}

// EnsureIndexes: a room's lines in time order. _id is the tie-break for lines
// made in the same millisecond, so paging by line id never skips or repeats.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "room", Value: 1}, {Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure room line indexes: %w", err)
	}
	// Posts of a session (room_unread) and one position per session and room.
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "authorSession", Value: 1}}, Options: options.Index().SetSparse(true)},
	}); err != nil {
		return fmt.Errorf("ensure room author indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.reads, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSession, Value: 1}, {Key: "room", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("ensure room read indexes: %w", err)
	}
	return s.ensureMemberIndexes(ctx)
}

// Insert stores a line.
func (s *Mongo) Insert(ctx context.Context, l *model.Line) error {
	if _, err := s.coll.InsertOne(ctx, l); err != nil {
		return fmt.Errorf("insert room line: %w", err)
	}
	return nil
}

// Find loads one line of a room.
func (s *Mongo) Find(ctx context.Context, name string, id bson.ObjectID) (*model.Line, error) {
	var l model.Line
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "room", Value: name}, {Key: "_id", Value: id}})).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("room line not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find room line: %w", err)
	}
	return &l, nil
}

// MarkDelivered adds the session to the line's delivered list.
func (s *Mongo) MarkDelivered(ctx context.Context, name string, id bson.ObjectID, session string) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "room", Value: name}, {Key: "_id", Value: id}})
	upd := bson.D{{Key: "$addToSet", Value: bson.D{{Key: "deliveredTo", Value: session}}}}
	if _, err := s.coll.UpdateOne(ctx, filter, upd); err != nil {
		return fmt.Errorf("mark room line delivered: %w", err)
	}
	return nil
}

// Newest returns the newest limit lines, oldest first.
func (s *Mongo) Newest(ctx context.Context, name string, limit int) ([]model.Line, error) {
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(limit))
	out, err := s.query(ctx, bson.D{{Key: "room", Value: name}}, opts)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// After returns up to limit lines after the given line, oldest first.
func (s *Mongo) After(ctx context.Context, name string, after *model.Line, limit int) ([]model.Line, error) {
	filter := bson.D{
		{Key: "room", Value: name},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldCreatedAt, Value: bson.D{{Key: "$gt", Value: after.CreatedAt}}}},
			bson.D{{Key: fieldCreatedAt, Value: after.CreatedAt}, {Key: "_id", Value: bson.D{{Key: "$gt", Value: after.ID}}}},
		}},
	}
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit))
	return s.query(ctx, filter, opts)
}

func (s *Mongo) query(ctx context.Context, filter bson.D, opts *options.FindOptionsBuilder) ([]model.Line, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, filter), opts)
	if err != nil {
		return nil, fmt.Errorf("find room lines: %w", err)
	}
	out := []model.Line{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode room lines: %w", err)
	}
	return out, nil
}
