package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// What an epic is waiting for after a look.
const (
	LookOver    = "over"    // nothing: the next event asks again
	LookWalking = "walking" // the end of its round
	LookLater   = "later"   // a review budget, for some hours
)

// Look gives the epic the round that it needs now and says what it waits for. It is safe to
// repeat, and to call without a reason: what the epic is decides, not what was told of it.
// person is whose machine walks, "" when nobody is known to have asked.
func (s *Rounds) Look(ctx context.Context, epicID bson.ObjectID, person string) (string, error) {
	before, err := s.latest(ctx, epicID, false)
	if err != nil {
		return "", err
	}
	if person == "" {
		if person, err = s.worker(ctx, epicID); err != nil {
			return "", err
		}
	}
	ask := &Ask{EpicID: epicID, Person: person, Event: true}
	r, err := s.Start(ctx, ask)
	if err == nil && before != nil && before.State == model.StateWalking && r.State == model.StateNotRun {
		// Its run was lost. The epic may have changed during the walk, and nobody tells of it
		// again. When it did not, this starts nothing.
		r, err = s.Start(ctx, ask)
	}
	var no *reaction.NotNow
	if errors.As(err, &no) {
		return LookLater, nil
	}
	if err != nil {
		return "", err
	}
	if r != nil && r.State == model.StateWalking {
		return LookWalking, nil
	}
	return LookOver, nil
}

// worker is a person whose machine worked on the epic, so it can also walk it. Without one it
// is the tenant, which is the person who made it.
func (s *Rounds) worker(ctx context.Context, epicID bson.ObjectID) (string, error) {
	epic, subs, _, err := s.Epics.read(ctx, epicID)
	if err != nil {
		return "", err
	}
	for _, t := range append([]*taskmodel.Task{epic}, subs...) {
		who, rerr := s.Runner(ctx, t.ID)
		if rerr != nil {
			return "", fmt.Errorf("find whose machine worked on %s: %w", t.Key, rerr)
		}
		if who != "" {
			return who, nil
		}
	}
	return epic.TenantID, nil
}
