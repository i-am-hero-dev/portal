package storage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// AtWork implements orchestrator.Seats.
func (f *Facts) AtWork(ctx context.Context, sessions []string, handed []bson.ObjectID, at time.Time) (map[string]bool, error) {
	return f.seats.atWork(ctx, sessions, handed, at)
}

func (e *Events) atWork(ctx context.Context, sessions []string, handed []bson.ObjectID, at time.Time) (map[string]bool, error) {
	if len(sessions) == 0 {
		return nil, nil
	}
	rows, err := e.sessionsOf(ctx, sessions)
	if err != nil {
		return nil, err
	}
	seats, err := e.seats(ctx, withoutTasks(rows, handed), at)
	if err != nil {
		return nil, err
	}
	reviews, err := e.reviewsNow(ctx, sessions, at)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for id, s := range rows {
		out[id] = !s.Closed && (seats[id].busy || len(reviews[id]) > 0)
	}
	return out, nil
}
