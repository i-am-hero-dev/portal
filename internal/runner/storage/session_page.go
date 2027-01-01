package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// SessionPage returns the events behind the last n lines of the page: the
// pieces of a message count as one line, a quiet event as none. It pins the upper confirmation before reading payloads. Cursor-only
// batches advance the bookmark too. A split batch keeps its confirmation as
// the query ceiling but only its delivered prefix is acknowledged by the UI.
func (s *SessionStore) SessionPage(ctx context.Context, run *model.Run, n int, after *int64) (model.SessionPage, error) {
	var page model.SessionPage
	now := utc.Now()
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "runID", Value: run.ID}, {Key: "expiresAt", Value: bson.M{"$gt": now}}})
	var last sessionBatch
	opts := options.FindOne().SetSort(bson.D{{Key: fieldSessionConfirmed, Value: -1}}).SetProjection(bson.M{fieldSessionConfirmed: 1})
	err := s.coll.FindOne(ctx, filter, opts).Decode(&last)
	if errors.Is(err, mongo.ErrNoDocuments) {
		page.Expired = run.SessionHigh > 0 || after != nil && *after > 0
		page.Cursor = run.SessionHigh
		return page, nil
	}
	if err != nil {
		return page, fmt.Errorf("read session cursor: %w", err)
	}
	page.Cursor = last.Confirmed
	ceiling := page.Cursor
	var first sessionBatch
	opts.SetSort(bson.D{{Key: fieldSessionConfirmed, Value: 1}}).SetProjection(sessionPositions())
	err = s.coll.FindOne(ctx, filter, opts).Decode(&first)
	if err != nil {
		return page, fmt.Errorf("read history start: %w", err)
	}
	page.Start = first.start()
	page.Expired = run.SessionLow > 0 && run.SessionLow < page.Start
	if after != nil && *after < page.Cursor {
		filter = append(filter, bson.E{Key: fieldSessionConfirmed, Value: bson.M{"$gt": *after, "$lte": page.Cursor}})
		ceiling, err = s.advance(ctx, filter, *after, n, &page)
		if err != nil {
			return page, err
		}
	}
	err = s.sessionTail(ctx, run, n, now, ceiling, &page)
	return page, err
}

func sessionPositions() bson.M {
	return bson.M{fieldSessionConfirmed: 1, "first": 1, "events.seq": 1, "_id": 0}
}

func (b *sessionBatch) start() int64 {
	if b.First > 0 {
		return b.First
	}
	if len(b.Events) > 0 {
		return b.Events[0].Seq
	}
	return b.Confirmed
}

// Read only sequence numbers on the forward scan. Bound both event count
// and batch count, including long runs of source-only replays.
func (s *SessionStore) advance(ctx context.Context, filter bson.D, after int64, n int, page *model.SessionPage) (int64, error) {
	opts := options.Find().SetProjection(sessionPositions()).SetLimit(int64(n)).SetSort(bson.D{{Key: fieldSessionConfirmed, Value: 1}})
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return 0, fmt.Errorf("read session positions: %w", err)
	}
	var batches []sessionBatch
	if err = cur.All(ctx, &batches); err != nil {
		return 0, fmt.Errorf("decode session positions: %w", err)
	}
	high := page.Cursor
	prev := after
	var positions []int64
	for i := range batches {
		b := &batches[i]

		for _, ev := range b.Events {
			if ev.Seq > after {
				positions = append(positions, ev.Seq)
			}
		}
		prev = b.Confirmed
		if len(positions) >= n {
			break
		}
	}
	if prev <= after {
		return 0, errors.New("session history changed during read")
	}
	page.Cursor = prev
	if len(positions) > n {
		slices.Sort(positions)
		page.Cursor = positions[n-1]
	}
	page.More = page.Cursor < high
	return prev, nil
}
