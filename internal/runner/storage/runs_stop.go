package storage

import (
	"context"
	"fmt"
	"maps"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// The two ways to ask the computer of a live run to end its agent. Both are
// one conditional write, so whatever the order, a run that a person stopped
// never counts as timed out: its work is not given to the next run.

// StopLive is the stop of a person. It replaces a stop for the run's time.
// False when the run is already over, or is one of an orchestrator whose agent
// has ended: nothing is left to stop there, and the mark of a person would keep
// what the run was started for from the next one.
func (s *RunStorage) StopLive(ctx context.Context, tenantID string, id bson.ObjectID, now time.Time) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.M{"_id": id, "tenantID": tenantID, "live": true, "$or": bson.A{
			bson.M{fieldOrchestrator: nil}, bson.M{fieldState: bson.M{"$ne": model.RunExited}},
		}},
		bson.A{bson.M{"$set": bson.M{fieldCancelRequested: true, "updatedAt": now, fieldOrchestrator: stoppedByPerson(now)}}})
	if err != nil {
		return false, fmt.Errorf("stop run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// stoppedByPerson notes in the job of an orchestrator run that a person stopped
// it, and since when its computer has been asked to end it: a second Stop gives
// it no more time ($min skips a missing one). Any other run has no such job and gets none.
func stoppedByPerson(now time.Time) bson.M {
	job := "$" + fieldOrchestrator
	return bson.M{"$cond": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$type": job}, "object"}},
		bson.M{"$mergeObjects": bson.A{job, bson.M{"overdueAt": bson.M{"$min": bson.A{job + ".overdueAt", now}}, "timedOut": false}}},
		job,
	}}
}

// StopOverdue is the stop of an orchestrator run that takes too long or is silent, once per
// run. A run that a person has stopped or is taking over only gets the time by
// which it has to end. False when there was nothing to stop, or when what seen
// waited for has come since: the session is healthy then.
func (s *RunStorage) StopOverdue(ctx context.Context, seen *model.Run, now time.Time) (bool, error) {
	byPerson := bson.M{"$or": bson.A{bson.M{"$eq": bson.A{"$" + fieldCancelRequested, true}}, bson.M{"$eq": bson.A{"$takeOverAfter", true}}}}
	still := bson.M{
		"_id": seen.ID, "tenantID": seen.TenantID, "live": true, fieldState: bson.M{"$in": bson.A{model.RunPreparing, model.RunRunning}},
		fieldOrchestrator: bson.M{opExists: true}, model.OverdueAtField: bson.M{opExists: false},
	}
	maps.Copy(still, waitedFor(seen, now))
	silent := seen.Silent(now)
	if silent {
		maps.Copy(still, silentSince(seen, now))
	}
	res, err := s.coll.UpdateOne(ctx,
		still,
		bson.A{bson.M{"$set": bson.M{
			model.OverdueAtField: now, "updatedAt": now, fieldCancelRequested: true,
			model.TimedOutField: bson.M{"$not": bson.A{byPerson}},
			model.SilentField:   bson.M{"$and": bson.A{silent, bson.M{"$not": bson.A{byPerson}}}},
		}}})
	if err != nil {
		return false, fmt.Errorf("stop overdue run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// waitedFor is what a run that is overdue has not done, as it was seen.
func waitedFor(seen *model.Run, now time.Time) bson.M {
	job := seen.Orchestrator
	switch {
	case job == nil:
		return nil
	case job.FinishAt != nil:
		return bson.M{model.FinishAtField: job.FinishAt}
	case job.Tick == nil:
		return bson.M{model.TickField: nil}
	}
	t := job.Tick
	still := bson.M{model.FinishAtField: nil, model.TickField + ".id": t.ID, model.TickEndedAtField: nil, fieldFullAt: t.FullAt}
	if t.ID != seen.ID && t.TakenAt == nil && now.Sub(t.Since()) < model.OrchestratorTime {
		still[fieldTakenAt] = nil // it is only late to take the message
	}
	return still
}
