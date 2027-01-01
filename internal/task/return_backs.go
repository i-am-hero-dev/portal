package task

import (
	"context"
	"errors"
	"fmt"
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ReturnActorID moves the tasks that ReturnBacks sends back.
const ReturnActorID = "review-unfixed"

// pushLag is how long a hand-over is left alone: the event of the push it names may come late.
const pushLag = 5 * time.Minute

// ReturnBacks sends back the tasks that were handed to review again on the head of a
// back: no review comes for them and nobody is woken.
type ReturnBacks struct {
	InReview func(ctx context.Context) ([]*model.Task, error) // of every tenant
	// Returned are those that ReturnActorID moved to in progress and that may be there still,
	// of every tenant: a fix stored while one was moved takes the move back.
	Returned func(ctx context.Context) ([]*model.Task, error)
	Tasks    updater
	Gate     BackGate
}

// Run looks at every task in review and every task it sent back; one that fails stops no other.
func (r *ReturnBacks) Run(ctx context.Context) error {
	returned, err := r.Returned(ctx)
	if err != nil {
		return fmt.Errorf("find the tasks sent back: %w", err)
	}
	found, err := r.InReview(ctx)
	if err != nil {
		return fmt.Errorf("find the tasks in review: %w", err)
	}
	as := func(t *model.Task) context.Context {
		return actor.Set(tenant.Set(ctx, t.TenantID), actor.Actor{ID: ReturnActorID, Type: actor.TypeSystem, Name: "iamhero"})
	}
	var errs []error
	for _, t := range returned {
		errs = append(errs, r.restore(as(t), t.ID.Hex()))
	}
	for _, t := range found {
		if at, _ := handOver(t); !at.IsZero() {
			errs = append(errs, r.giveBack(as(t), t.ID.Hex()))
		}
	}
	return errors.Join(errs...)
}

func (r *ReturnBacks) giveBack(ctx context.Context, id string) error {
	sent := false
	_, err := UpdateCompared(ctx, r.Tasks, id, func(t *model.Task) (*UpdateInput, error) {
		at, openOnly := handOver(t)
		if at.IsZero() || utc.Now().Sub(at) < pushLag {
			return nil, nil //nolint:nilnil // moved since it was found, or its push may be on the way
		}
		back, sha, err := r.Gate.unfixed(ctx, t, nil, openOnly)
		if err != nil || back == nil || at.Before(back.CreatedAt) {
			return nil, err // a back that left the task in review is no hand-over of it
		}
		sent = true
		st, why := model.StatusInProgress, "the back of "+sha+" is not fixed"
		return &UpdateInput{Status: &st, Reason: &why, SentBackAt: sha}, nil
	})
	if err != nil || !sent {
		return err
	}
	return r.restore(ctx, id)
}

// restore returns a task to review when a fix or an ok raced the write that sent it back,
// which comments do not guard. The next sweep makes up a failed read, until somebody else
// moves the task.
func (r *ReturnBacks) restore(ctx context.Context, id string) error {
	_, err := UpdateCompared(ctx, r.Tasks, id, func(t *model.Task) (*UpdateInput, error) {
		status, move := t.WorkMove()
		if status != model.StatusInProgress || move == nil || move.ChangedBy != ReturnActorID {
			return nil, nil //nolint:nilnil // somebody else moved it since
		}
		fixed, err := r.Gate.fixedSince(ctx, t, move, byNoAgent(t))
		if err != nil || !fixed {
			return nil, err
		}
		st, why := model.StatusReview, "it was fixed while it was sent back"
		return &UpdateInput{Status: &st, Reason: &why, RestoresReview: true}, nil
	})
	return err
}
