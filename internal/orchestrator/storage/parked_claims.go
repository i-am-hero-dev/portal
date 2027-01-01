package storage

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// parkedPatience is more than taskmodel.MaxParkedWait and the time iamhero needs to
// release the claim: one that is still there was not released.
const parkedPatience = 20 * time.Minute

// Holder implements orchestrator.Holders.
func (e *Events) Holder(ctx context.Context, actorID string, at time.Time) (*orchestrator.Holder, error) {
	rows, err := e.holding(ctx, actorID)
	if err != nil || len(rows) == 0 {
		return &orchestrator.Holder{}, err
	}
	seats, err := e.seats(ctx, rows, at)
	if err != nil {
		return nil, err
	}
	h := &orchestrator.Holder{}
	for id := range rows {
		h.Sessions = append(h.Sessions, id)
		if seats[id].busy {
			h.BusyIn = id
		}
	}
	slices.Sort(h.Sessions)
	return h, nil
}

// holding returns the open sessions that a claim of this actor id is of.
func (e *Events) holding(ctx context.Context, actorID string) (map[string]*eventmodel.Session, error) {
	_, name, _ := strings.Cut(actorID, "#")
	if name == "" {
		return nil, nil // a claim without a session
	}
	// A claim from before the plugin sent the start mark is held without it.
	caller := bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(actorID) + "(-[0-9]+)?$"}}
	found, err := find[eventmodel.Session](ctx, e.sessions, bson.D{{Key: opOr, Value: bson.A{
		bson.D{{Key: fieldSession, Value: name}}, bson.D{{Key: "mcpCallers", Value: caller}},
	}}}, fieldSession)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	ids := make([]string, len(found))
	for i := range found {
		ids[i] = found[i].SessionID
	}
	rows, err := e.sessionsOf(ctx, ids)
	for id, s := range rows {
		if s.Closed || !s.Holds(actorID) {
			delete(rows, id)
		}
	}
	return rows, err
}

// parkedClaims: urgent tasks whose claim only waits for longer than it may, while the holder
// works on another task or is not known. iamhero releases the first kind by itself, so
// that failed; it never releases the second.
func (e *Events) parkedClaims(ctx context.Context, b *board) ([]model.Event, error) {
	var out []model.Event
	for i := range b.tasks {
		t := &b.tasks[i]
		if t.Status != taskmodel.StatusInProgress || !taskmodel.IsUrgent(t.Priority) || !t.Claim.ActiveAt(b.q.At) || t.Claim.Waits == nil ||
			!t.Claim.Waits.At.Before(b.q.At.Add(-parkedPatience)) {
			continue
		}
		h, err := e.Holder(ctx, t.Claim.ActorID, b.q.At)
		if err != nil {
			return nil, err
		}
		if len(h.Sessions) == 0 || h.BusyIn != "" {
			out = append(out, model.Event{Kind: model.EventParked, At: t.Claim.Waits.At, TaskKey: t.Key, SessionID: h.BusyIn})
		}
	}
	return out, nil
}
