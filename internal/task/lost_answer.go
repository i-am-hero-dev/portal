package task

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const (
	// lostTries is how often a write with an unknown end is sent again.
	lostTries = 3
	// lostTime is how long new tries are started. It is counted from the lost
	// answer: the write itself may have waited longer than that.
	lostTime = 3 * time.Second
	// lostWait is the time of one call of a try. The read has its own, so a try
	// whose write waits in vain still looks at what is stored.
	lostWait = 2 * time.Second
	// writesKept is how many write ids a task carries. Every save keeps the ids
	// it read, so an id is still there after a few newer saves.
	writesKept = 5
)

// StoreGuarded stores a task that was read with t.PendingRev. An error of the
// database does not say whether the write was made: a spent timeout may have lost
// only the answer. So the same write is sent again, also after the end of the
// request. The counter lets it through once at most; when it no longer fits, the
// id of the write in the stored task tells whether the first one was made.
//
// nil means stored, ErrTaskChanged that somebody was faster. Any other error is
// one that no try could settle.
func StoreGuarded(ctx context.Context, st readWriter, t *model.Task) error {
	id := bson.NewObjectID()
	kept := t.Writes[max(0, len(t.Writes)-writesKept+1):]
	t.Writes = append(slices.Clone(kept), id)
	sent := *t // for the next tries: Update changes what it is given

	if err := ctx.Err(); err != nil {
		return err // nothing was sent yet
	}
	first := st.Update(ctx, t)
	if first == nil || errx.IsDomainError(first) {
		return first
	}
	ctx, start := context.WithoutCancel(ctx), time.Now()
	for try := 0; try < lostTries && time.Since(start) < lostTime; try++ {
		time.Sleep(time.Duration(try) * 50 * time.Millisecond)
		*t = sent
		err := inTime(ctx, func(ctx context.Context) error { return st.Update(ctx, t) })
		if err == nil {
			return nil
		}
		var stored *model.Task
		readErr := inTime(ctx, func(ctx context.Context) (err error) {
			stored, err = st.FindByID(ctx, t.ID)
			return err
		})
		switch {
		case readErr == nil && slices.Contains(stored.Writes, id):
			// The counter of this write: somebody may have saved the task since.
			t.Rev = *sent.PendingRev + 1
			t.PendingRev, t.PendingHostedStop, t.PendingTier = nil, false, nil
			return nil
		case errors.Is(readErr, ErrTaskNotFound):
			return ErrTaskNotFound
		case readErr == nil && errx.IsDomainError(err):
			return err
		}
	}
	return first
}

// inTime runs one call of a try within lostWait.
func inTime(ctx context.Context, call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, lostWait)
	defer cancel()
	return call(ctx)
}

// creator is the part of Storage that StoreNew needs.
type creator interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	Create(ctx context.Context, t *model.Task) error
}

// StoreNew is StoreGuarded for a new task: its id is chosen here, so a second try
// cannot make a second task.
func StoreNew(ctx context.Context, st creator, t *model.Task) error {
	if err := ctx.Err(); err != nil {
		return err // nothing was sent yet
	}
	t.ID = bson.NewObjectID()
	first := st.Create(ctx, t)
	if first == nil || errx.IsDomainError(first) {
		return first
	}
	ctx, start := context.WithoutCancel(ctx), time.Now()
	for try := 0; try < lostTries && time.Since(start) < lostTime; try++ {
		time.Sleep(time.Duration(try) * 50 * time.Millisecond)
		err := inTime(ctx, func(ctx context.Context) error { return st.Create(ctx, t) })
		if err == nil {
			return nil
		}
		readErr := inTime(ctx, func(ctx context.Context) (err error) {
			_, err = st.FindByID(ctx, t.ID)
			return err
		})
		switch {
		case readErr == nil:
			return nil // the refusal was about the task of the first try
		case errors.Is(readErr, ErrTaskNotFound) && errx.IsDomainError(err):
			return err
		}
	}
	return first
}
