package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// Startable implements orchestrator.WorkEvents.
func (e *Events) Startable(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]taskmodel.Task, error) {
	rows, err := e.startable(ctx, projectID, at)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	of := make([]*taskmodel.Task, len(rows))
	for i := range rows {
		of[i] = &rows[i]
	}
	backs, err := e.standingBacks(ctx, of)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return backs[t.ID] != nil }), nil //nolint:gocritic // a few
}

// UnsentWork implements orchestrator.Events.
func (e *Events) UnsentWork(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]orchestrator.UnheldBack, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil},
		// The note alone could be typed into assign_task; the actor id is that of iamhero.
		{Key: "assignment.note", Value: orchestrator.WorkNote}, {Key: "assignment.byID", Value: orchestrator.HandOutActor}, {Key: "assignment.expiresAt", Value: bson.D{{Key: "$gt", Value: at}}},
	})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := bson.A{}
	for i := range rows {
		if id, perr := bson.ObjectIDFromHex(rows[i].Assignment.MessageID); perr == nil {
			ids = append(ids, id)
		}
	}
	sent, err := find[agentmsg.Message](ctx, e.messages, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}},
		fieldID, "recalledAt", "leaseUntil", "deliveredAt", "uncertainAt", "seenAt")
	if err != nil {
		return nil, err
	}
	stored := map[string]bool{}
	for i := range sent {
		if !givenUp(&sent[i], at) {
			stored[sent[i].ID.Hex()] = true
		}
	}
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return stored[t.Assignment.MessageID] || t.Claim.ActiveAt(at) }) //nolint:gocritic // a few
	if len(rows) == 0 {
		return nil, nil
	}
	// Also those that can no longer be started: Send checks each again and takes back the
	// assignment of one that cannot, so that it does not keep its session busy.
	out := make([]orchestrator.UnheldBack, len(rows))
	for i := range rows {
		out[i] = orchestrator.UnheldBack{Task: &rows[i], Work: true, Unsent: true, At: rows[i].Assignment.AssignedAt}
	}
	return out, nil
}

// ReadyNow implements orchestrator.WorkEvents.
func (e *Events) ReadyNow(ctx context.Context, t *taskmodel.Task, at time.Time) (bool, error) {
	ids, err := e.nextActions(ctx, t.ProjectID, at)
	if err != nil || !slices.Contains(ids, t.ID) {
		return false, err
	}
	rows, err := e.readyOf(ctx, t.ProjectID, []taskmodel.Task{*t}, at)
	return len(rows) == 1, err
}

// reviewsLeft returns one of these tasks that nobody reviews, or that has its ok, waits for
// nothing and is not closed: what the heartbeat calls stuck (unreviewed), without its delays.
// One that is blocked, has an open subtask or waits for a reader of its text is left out.
func (e *Events) reviewsLeft(ctx context.Context, projectID bson.ObjectID, rows []taskmodel.Task, at time.Time) (*orchestrator.CriticalStep, error) {
	rows = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return passive(&t, at) }) //nolint:gocritic // a few
	rows, err := e.afterBackOrDecision(ctx, projectID, rows, at)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	b, err := e.board(ctx, &orchestrator.StuckQuery{ProjectID: projectID, At: at})
	if err != nil {
		return nil, err
	}
	b.tasks = slices.DeleteFunc(rows, func(t taskmodel.Task) bool { return b.blocked[t.ID] || b.parents[t.ID] }) //nolint:gocritic // a few
	left, err := e.unreviewed(ctx, b)
	if err != nil {
		return nil, err
	}
	first, err := e.firstDoable(ctx, b, left)
	if err != nil || first == nil {
		return nil, err
	}
	step := orchestrator.CriticalUnclosed
	if first.Kind == model.EventUnreviewed {
		step = orchestrator.CriticalUnread
	}
	return &orchestrator.CriticalStep{TaskKey: first.TaskKey, Step: step}, nil
}

// ReserveSession implements orchestrator.WorkEvents: a conditional write on the row of the
// session, so that of two looks, also of two projects, only one gives it a task now.
func (e *Events) ReserveSession(ctx context.Context, sessionID string, look bson.ObjectID, until, at time.Time) (bool, error) {
	res, err := e.sessions.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "sessionID", Value: sessionID},
		{Key: opOr, Value: bson.A{
			bson.D{{Key: fieldHandoutUntil, Value: nil}}, bson.D{{Key: fieldHandoutUntil, Value: bson.D{{Key: "$lte", Value: at}}}}, bson.D{{Key: fieldHandoutBy, Value: look}},
		}},
	}), bson.D{{Key: "$set", Value: bson.D{{Key: fieldHandoutUntil, Value: until}, {Key: fieldHandoutBy, Value: look}}}})
	if err != nil {
		return false, fmt.Errorf("reserve session %s for a hand-out: %w", sessionID, err)
	}
	return res.MatchedCount == 1, nil
}

// EndLook implements orchestrator.WorkEvents. The condition on the look keeps what another
// one took after the time of this one was over.
func (e *Events) EndLook(ctx context.Context, sessions []string, look bson.ObjectID) error {
	if len(sessions) == 0 {
		return nil
	}
	_, err := e.sessions.UpdateMany(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "sessionID", Value: bson.D{{Key: opIn, Value: sessions}}}, {Key: fieldHandoutBy, Value: look},
	}), bson.D{{Key: "$unset", Value: bson.D{{Key: fieldHandoutUntil, Value: ""}, {Key: fieldHandoutBy, Value: ""}}}})
	if err != nil {
		return fmt.Errorf("give back the sessions of a look: %w", err)
	}
	return nil
}

// fieldHandoutUntil is when the reservation of a session for a hand-out ends, and
// fieldHandoutBy the look that holds it.
const (
	fieldHandoutUntil = "handoutUntil"
	fieldHandoutBy    = "handoutBy"
)
