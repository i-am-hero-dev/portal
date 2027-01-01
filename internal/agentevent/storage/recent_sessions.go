package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// fieldLastEventAt orders the sessions list (index in indexes.go).
const fieldLastEventAt = "lastEventAt"

// RecentSessions returns the person's sessions whose last event is after
// since, newest first. Served by the (tenantID, lastEventAt) index.
func (s *MongoStorage) RecentSessions(ctx context.Context, since time.Time, limit int) ([]model.Session, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldLastEventAt, Value: bson.D{{Key: "$gt", Value: since}}}})
	opts := options.Find().SetSort(bson.D{{Key: fieldLastEventAt, Value: -1}}).SetLimit(int64(limit))
	cur, err := s.sessions.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find recent sessions: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode recent sessions: %w", err)
	}
	return out, nil
}

// SessionsHolding implements agentevent.RecentSessionStorage. A claude process
// that ran several sessions in turn (/clear) gives them all the same caller, so
// the order says which of them is meant.
func (s *MongoStorage) SessionsHolding(ctx context.Context, ids, actorIDs []string) ([]model.Session, error) {
	if len(ids)+len(actorIDs) == 0 {
		return nil, nil
	}
	named := append(make([]string, 0, len(ids)+len(actorIDs)), ids...)
	for _, a := range actorIDs { // Codex and Pi are named by the session id itself
		if _, name, ok := strings.Cut(a, "#"); ok && name != "" {
			named = append(named, name)
		}
	}
	or := bson.A{bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: named}}}}}
	if len(actorIDs) > 0 {
		or = append(or, bson.D{{Key: fieldMCPCallers, Value: bson.D{{Key: "$in", Value: actorIDs}}}})
	}
	if len(named) == 0 {
		or = or[1:]
	}
	cur, err := s.sessions.Find(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "$or", Value: or}}),
		options.Find().SetSort(bson.D{{Key: fieldLastEventAt, Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find sessions that hold tasks: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode sessions that hold tasks: %w", err)
	}
	slices.SortStableFunc(out, func(a, b model.Session) int {
		switch {
		case a.Closed == b.Closed:
			return 0
		case b.Closed:
			return -1
		}
		return 1
	})
	return out, nil
}
