package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// tailReader collects the events of one page of a session.
type tailReader struct {
	coll    *mongo.Collection
	now     time.Time
	cursor  int64 // the newest event of the page
	rows    tailRows
	covered []int64
}

// batches matches the kept batches of the session by their confirmation.
func (r *tailReader) batches(ctx context.Context, confirmed bson.M, extra ...bson.E) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{
		{Key: "runID", Value: r.rows.run.ID},
		{Key: fieldSessionConfirmed, Value: confirmed},
		{Key: "expiresAt", Value: bson.M{"$gt": r.now}},
	}, extra...))
}

func sessionBatches(order int) *options.FindOptionsBuilder {
	return options.Find().SetSort(bson.D{{Key: fieldSessionConfirmed, Value: order}}).SetProjection(bson.M{fieldSessionConfirmed: 1, "events": 1, "first": 1, "gap": 1, "positions": 1, "_id": 0})
}

// back walks the confirmation index backwards. A replay can advance
// the cursor without storing any events, or fill a hole in an older range.
// Confirmed bounds every sequence in its batch, so once it falls below the
// oldest retained sequence there is no need to read the rest of the log.
// cut: it stopped at limit events or in a long message, not at the end of the
// page or of the log.
func (r *tailReader) back(ctx context.Context, ceiling int64, limit int) (cut bool, err error) {
	cur, err := r.coll.Find(ctx, r.batches(ctx, bson.M{"$lte": ceiling}), sessionBatches(-1).SetBatchSize(int32(r.rows.n+2)))
	if err != nil {
		return false, fmt.Errorf("find session tail: %w", err)
	}
	defer func() { err = errors.Join(err, cur.Close(ctx)) }()
	for cur.Next(ctx) {
		cur.SetBatchSize(tailBatch)
		var b sessionBatch
		if err := cur.Decode(&b); err != nil {
			return false, fmt.Errorf("decode session tail: %w", err)
		}
		if r.rows.full && b.Confirmed < r.rows.oldest() {
			break
		}
		if !r.rows.full && (len(r.rows.list) >= limit || r.rows.pieces >= longMessage && r.rows.endsInPiece()) {
			return true, nil
		}
		r.covered = b.cover(r.covered)
		for i := range slices.Backward(b.Events) { // newest first, as the batches
			if b.Events[i].Seq <= r.cursor {
				r.rows.add(&b.Events[i])
			}
		}
	}
	return false, cur.Err()
}

// complete reads the oldest message from its beginning. Of one with more than
// maxMessage pieces the page keeps the beginning, so that what a person reads
// stays where it is while the end still grows. It returns the confirmation
// from which back can go on.
func (r *tailReader) complete(ctx context.Context) (int64, error) {
	oldest := r.rows.oldest()
	// The event before the message is the newest one that is not text.
	var before sessionBatch
	notText := bson.E{Key: "events", Value: bson.M{"$elemMatch": bson.M{"kind": bson.M{"$ne": string(agent.EventText)}}}}
	err := r.coll.FindOne(ctx, r.batches(ctx, bson.M{"$lt": oldest}, notText),
		options.FindOne().SetSort(bson.D{{Key: fieldSessionConfirmed, Value: -1}}).SetProjection(bson.M{fieldSessionConfirmed: 1, "events.seq": 1, "events.kind": 1, "_id": 0})).Decode(&before)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return 0, fmt.Errorf("find the start of a message: %w", err)
	}
	var last int64 // the event before the message
	for i := range before.Events {
		if before.Events[i].Kind != string(agent.EventText) {
			last = before.Events[i].Seq
		}
	}
	head, err := r.head(ctx, before.Confirmed, last, oldest)
	if err != nil {
		return 0, err
	}
	if len(head) >= maxMessage {
		// Nothing is missing between the beginning and the newest piece: it
		// was not read.
		end := r.rows.skipToNewestPiece()
		for seq := head[len(head)-1].Seq + 1; seq < end; seq++ {
			r.covered = append(r.covered, seq)
		}
	}
	for i := range slices.Backward(head) {
		r.rows.add(&head[i])
	}
	r.rows.pieces = 0 // done with this message
	return before.Confirmed, nil
}

// head reads the pieces between two events, oldest first, at most maxMessage.
func (r *tailReader) head(ctx context.Context, from, after, until int64) (out []model.SessionEvent, err error) {
	cur, err := r.coll.Find(ctx, r.batches(ctx, bson.M{"$gte": from, "$lt": until}), sessionBatches(1).SetBatchSize(tailBatch).SetLimit(maxMessage+1))
	if err != nil {
		return nil, fmt.Errorf("find the beginning of a message: %w", err)
	}
	defer func() { err = errors.Join(err, cur.Close(ctx)) }()
	for len(out) < maxMessage && cur.Next(ctx) {
		var b sessionBatch
		if err := cur.Decode(&b); err != nil {
			return nil, fmt.Errorf("decode the beginning of a message: %w", err)
		}
		r.covered = b.cover(r.covered)
		for i := range b.Events {
			if seq := b.Events[i].Seq; seq > after && seq < until {
				out = append(out, b.Events[i])
			}
		}
	}
	return out, cur.Err()
}
