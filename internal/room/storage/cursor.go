package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// Cursor returns how far the session read the room.
func (s *Mongo) Cursor(ctx context.Context, session, room string) (*model.Cursor, error) {
	var c model.Cursor
	err := s.reads.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: session}, {Key: "room", Value: room}})).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("no read position")
	}
	if err != nil {
		return nil, fmt.Errorf("find room cursor: %w", err)
	}
	return &c, nil
}

// SetCursor moves the session's position to the line (creates it first time).
func (s *Mongo) SetCursor(ctx context.Context, session, room string, line *model.Line, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: session}, {Key: "room", Value: room}})
	upd := bson.D{{Key: "$set", Value: bson.D{
		{Key: "lineID", Value: line.ID}, {Key: "lineAt", Value: line.CreatedAt}, {Key: "updatedAt", Value: at},
	}}}
	if _, err := s.reads.UpdateOne(ctx, filter, upd, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("set room cursor: %w", err)
	}
	return nil
}

// Cursors lists the rooms the session has read.
func (s *Mongo) Cursors(ctx context.Context, session string) ([]model.Cursor, error) {
	cur, err := s.reads.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: session}}))
	if err != nil {
		return nil, fmt.Errorf("find room cursors: %w", err)
	}
	out := []model.Cursor{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode room cursors: %w", err)
	}
	return out, nil
}

// PostedRooms lists the rooms the session has said something in.
func (s *Mongo) PostedRooms(ctx context.Context, session string) ([]string, error) {
	var rooms []string
	res := s.coll.Distinct(ctx, "room", mg.MustWithTenant(ctx, bson.D{{Key: "authorSession", Value: session}}))
	if err := res.Decode(&rooms); err != nil {
		return nil, fmt.Errorf("find posted rooms: %w", err)
	}
	return rooms, nil
}

// CountUnread counts the room's lines after the cursor that the session did
// not write, and returns the time of the room's newest line.
func (s *Mongo) CountUnread(ctx context.Context, room, session string, cur *model.Cursor) (int64, time.Time, error) {
	filter := bson.D{{Key: "room", Value: room}, {Key: "authorSession", Value: bson.D{{Key: "$ne", Value: session}}}}
	if cur != nil {
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldCreatedAt, Value: bson.D{{Key: "$gt", Value: cur.LineAt}}}},
			bson.D{{Key: fieldCreatedAt, Value: cur.LineAt}, {Key: "_id", Value: bson.D{{Key: "$gt", Value: cur.LineID}}}},
		}})
	}
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, filter))
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("count unread room lines: %w", err)
	}
	if n == 0 {
		return 0, time.Time{}, nil
	}
	var newest model.Line
	opts := options.FindOne().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}})
	if err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "room", Value: room}}), opts).Decode(&newest); err != nil {
		return 0, time.Time{}, fmt.Errorf("find newest room line: %w", err)
	}
	return n, newest.CreatedAt, nil
}
