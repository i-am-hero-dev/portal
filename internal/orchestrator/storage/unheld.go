package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// UnheldBacks implements orchestrator.Events.
func (e *Events) UnheldBacks(ctx context.Context, q *orchestrator.StuckQuery, sessions []string) ([]orchestrator.UnheldBack, error) {
	b, err := e.board(ctx, q)
	if err != nil {
		return nil, err
	}
	var tasks []*taskmodel.Task
	for i := range b.tasks {
		t := &b.tasks[i]
		// One that is assigned can still wait for its message.
		if b.workable(t) && !parked(t, q.At) && !asksOwner(t) && (!b.taken(t) || t.Assignment.ActiveAt(q.At) && t.Assignment.SeenAt == nil) {
			tasks = append(tasks, t)
		}
	}
	backs, err := e.standingBacks(ctx, tasks)
	if err != nil || len(backs) == 0 {
		return nil, err
	}
	tasks = slices.DeleteFunc(tasks, func(t *taskmodel.Task) bool { return backs[t.ID] == nil })
	undecided, err := e.undecided(ctx, q.ProjectID, tasks)
	if err != nil {
		return nil, err
	}
	ready, err := e.readyAgain(ctx, tasks)
	if err != nil {
		return nil, err
	}
	if err = e.deployed(ctx, tasks, saidBacks(backs), ready); err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	authors, err := e.Backs(ctx, ids, sessions, q.At)
	if err != nil {
		return nil, err
	}
	out := make([]orchestrator.UnheldBack, 0, len(tasks))
	for _, t := range tasks {
		if v := backs[t.ID]; !undecided[t.Key] {
			u := orchestrator.UnheldBack{Task: t, Verdict: v.id, At: v.at, Conflict: v.verdict == nil, Ready: ready[t.ID], Author: authors[t.ID]}
			for _, r := range t.Refusals {
				if r.At.After(v.at) {
					u.Refused = append(u.Refused, r.SessionID)
				}
			}
			out = append(out, u)
		}
	}
	if err = e.addTries(ctx, out, sessions, q.At); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(u orchestrator.UnheldBack) bool { //nolint:gocritic // a few
		return u.Task.Assignment.ActiveAt(q.At) && !u.Unsent
	}), nil
}

// parked: the task waits for a date, or for its check against the PRD.
func parked(t *taskmodel.Task, at time.Time) bool {
	return t.DeferUntil != nil && t.DeferUntil.After(at) || t.PRDReview.Awaiting(at)
}

// reviewsAndReports are the verdicts and the reports on the tasks, the oldest first.
func (e *Events) reviewsAndReports(ctx context.Context, taskIDs []bson.ObjectID) ([]taskmodel.Comment, error) {
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: taskIDs}}}, {Key: "deletedAt", Value: nil}, {Key: "mergedFrom", Value: bson.D{{Key: opIn, Value: bson.A{nil, ""}}}},
		{Key: opOr, Value: bson.A{bson.D{{Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}}}, bson.D{{Key: "report", Value: bson.D{{Key: "$ne", Value: nil}}}}}},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "authorID", "authorType", fieldReview, "report.state", "report.commits")
	return decidingHere(rows), err
}

// undecided are the keys of the tasks with a decision that waits for the other model.
func (e *Events) undecided(ctx context.Context, projectID bson.ObjectID, tasks []*taskmodel.Task) (map[string]bool, error) {
	events := make([]model.Event, len(tasks))
	for i, t := range tasks {
		events[i] = model.Event{TaskKey: t.Key, Status: t.Status}
	}
	if err := e.addDecisions(ctx, projectID, events); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for i := range events {
		out[events[i].TaskKey] = events[i].Undecided != nil
	}
	return out, nil
}

// addTries counts the messages that are stored for each back, and finds the assignments
// active at that moment whose message is not. One that ran out holds nothing: such a back is
// handed out anew.
func (e *Events) addTries(ctx context.Context, backs []orchestrator.UnheldBack, sessions []string, at time.Time) error {
	type try struct {
		back    int
		session string
	}
	ranges, tries, steps := bson.A{}, map[string]try{}, bson.A{}
	for i := range backs {
		u, to := &backs[i], sessions
		u.Tries = map[string]int{}
		if a := u.Task.Assignment; a != nil && !slices.Contains(sessions, a.SessionID) {
			to = append(slices.Clone(sessions), a.SessionID)
		}
		for _, session := range to {
			first, last := u.MessageIDs(session)
			ranges = append(ranges, bson.D{{Key: fieldID, Value: bson.D{{Key: "$gte", Value: first}, {Key: "$lte", Value: last}}}})
			step := orchestrator.StepOf(first)
			tries[step], steps = try{i, session}, append(steps, step)
		}
	}
	if len(ranges) == 0 {
		return nil
	}
	ranges = append(ranges, bson.D{{Key: "step", Value: bson.D{{Key: opIn, Value: steps}}}})
	rows, err := find[agentmsg.Message](ctx, e.messages, bson.D{{Key: "$or", Value: ranges}},
		fieldID, "recalledAt", "leaseUntil", "deliveredAt", "uncertainAt", "seenAt")
	if err != nil {
		return err
	}
	stored := map[bson.ObjectID]bool{}
	for i := range rows {
		if givenUp(&rows[i], at) {
			continue
		}
		t := tries[orchestrator.StepOf(rows[i].ID)]
		backs[t.back].Tries[t.session]++
		stored[rows[i].ID] = true
	}
	for i := range backs {
		if a := backs[i].Task.Assignment; a.ActiveAt(at) {
			id, perr := bson.ObjectIDFromHex(a.MessageID)
			_, ours := tries[orchestrator.StepOf(id)]
			backs[i].Unsent = perr == nil && ours && !stored[id]
		}
	}
	return nil
}

// SentBack implements orchestrator.Events.
func (e *Events) SentBack(ctx context.Context, t *taskmodel.Task) (bool, error) {
	v, err := e.standingBacks(ctx, []*taskmodel.Task{t})
	return v[t.ID] != nil, err
}

// givenUp: m is a barrier or was taken back before anybody got it, and no runner writes it now.
func givenUp(m *agentmsg.Message, at time.Time) bool {
	return m.NeverShown() && (m.LeaseUntil == nil || !m.LeaseUntil.After(at))
}
