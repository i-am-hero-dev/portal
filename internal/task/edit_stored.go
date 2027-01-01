package task

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// WriteTries is how often a write reads the task again when somebody wrote it
// between the read and the write.
const WriteTries = 5

// readWriter is the part of Storage that EditStored needs.
type readWriter interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	Update(ctx context.Context, t *model.Task) error
}

// EditStored reads a task, lets edit change it and stores it. storage.Update writes
// the whole task, so the write holds only while the task is as it was read;
// otherwise edit runs again on the newer one. Every write of a task that was not
// read in this call goes through here or through Service.Update.
//
// edit returns false when there is nothing to write; the task is then returned
// as read. It may run several times: it changes only the task it is given. A write
// whose answer was lost counts as written (StoreGuarded); ctx may be over by then,
// so what must follow the write runs without its end.
func EditStored(ctx context.Context, st readWriter, id bson.ObjectID, edit func(*model.Task) (bool, error)) (t *model.Task, written bool, err error) {
	for range WriteTries {
		if t, err = st.FindByID(ctx, id); err != nil {
			return nil, false, err
		}
		rev := t.Rev
		var write bool
		if write, err = edit(t); err != nil || !write {
			return t, false, err
		}
		t.PendingRev = &rev
		if err = StoreGuarded(ctx, st, t); err == nil {
			return t, true, nil
		}
		if !errors.Is(err, ErrTaskChanged) {
			return nil, false, err
		}
	}
	return nil, false, err
}

// updater is the part of Service that UpdateCompared needs.
type updater interface {
	GetByID(ctx context.Context, id string) (*model.Task, error)
	Update(ctx context.Context, id string, input *UpdateInput) (*model.Task, error)
}

// UpdateCompared saves an input that was made from the stored task, such as a
// whole list with one entry more; nil means there is nothing to write. The write
// holds only for the task compare saw: when somebody was faster, the newer task
// is read and compared again.
func UpdateCompared(ctx context.Context, svc updater, id string, compare func(*model.Task) (*UpdateInput, error)) (*model.Task, error) {
	for i := 1; ; i++ {
		t, err := svc.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		input, err := compare(t)
		if err != nil || input == nil {
			return t, err
		}
		input.From = t
		saved, err := svc.Update(ctx, id, input)
		if i < WriteTries && errors.Is(err, ErrTaskChanged) {
			continue
		}
		return saved, err
	}
}
