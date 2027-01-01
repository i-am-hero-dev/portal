package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// refusedFor is how long one refusal of handed-out work keeps a session without work.
const refusedFor = 30 * time.Minute

// Paused implements orchestrator.WorkEvents. It counts the refusals of work since the session
// last asked for work or claimed a task: one pauses it for refusedFor, two until it does.
func (e *Events) Paused(ctx context.Context, sessions []string, at time.Time) ([]string, error) {
	refused, err := e.refusedWork(ctx, sessions)
	if err != nil || len(refused) == 0 {
		return nil, err
	}
	since, err := e.lastWanted(ctx, refused)
	if err != nil {
		return nil, err
	}
	var out []string
	for id, times := range refused {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return !t.After(since[id]) })
		if len(times) > 1 || len(times) == 1 && at.Before(times[0].Add(refusedFor)) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

// refusedWork is when each of the sessions gave back work of the hand-out, in any project.
func (e *Events) refusedWork(ctx context.Context, sessions []string) (map[string][]time.Time, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "workRefusals.sessionID", Value: bson.D{{Key: opIn, Value: sessions}}}}, "workRefusals")
	if err != nil {
		return nil, err
	}
	out := map[string][]time.Time{}
	for i := range rows {
		for _, r := range rows[i].WorkRefusals {
			if slices.Contains(sessions, r.SessionID) {
				out[r.SessionID] = append(out[r.SessionID], r.At)
			}
		}
	}
	return out, nil
}

// fieldAskedAt is on the row of a session: when it last asked for work.
const fieldAskedAt = "askedForWorkAt"

// wants keeps the newest of the times at which the session asked for work.
func (e *Events) wants(ctx context.Context, sessionID string, at time.Time) error {
	_, err := e.sessions.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: sessionID}}),
		bson.D{{Key: "$max", Value: bson.D{{Key: fieldAskedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("note that session %s asked for work: %w", sessionID, err)
	}
	return nil
}

// lastWanted is when each of the sessions last asked for work or claimed a task, as far as
// that is after its first refusal.
func (e *Events) lastWanted(ctx context.Context, refused map[string][]time.Time) (map[string]time.Time, error) {
	var ids []string
	var first time.Time
	for id, times := range refused {
		ids = append(ids, id)
		if low := slices.MinFunc(times, time.Time.Compare); first.IsZero() || low.Before(first) {
			first = low
		}
	}
	out := map[string]time.Time{}
	later := func(id string, at time.Time) {
		if at.After(out[id]) {
			out[id] = at
		}
	}
	asks, err := find[model.Ask](ctx, e.asks, bson.D{{Key: fieldSession, Value: bson.D{{Key: opIn, Value: ids}}}}, fieldSession, "at")
	if err != nil {
		return nil, err
	}
	for i := range asks {
		later(asks[i].SessionID, asks[i].At)
	}
	// One read of the sessions: the mark of their last ask and whose claims are theirs.
	rows, err := e.sessionRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		later(rows[i].SessionID, rows[i].AskedForWorkAt)
	}
	claimed, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "claimStarts.at", Value: bson.D{{Key: "$gt", Value: first}}}}, "claimStarts")
	if err != nil {
		return nil, err
	}
	for i := range claimed {
		for _, c := range claimed[i].ClaimStarts {
			for _, s := range rows {
				if s.Holds(c.ByID) {
					later(s.SessionID, c.At)
				}
			}
		}
	}
	return out, nil
}
