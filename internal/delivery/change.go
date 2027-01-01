package delivery

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

// changeTries bounds how often Change starts over. Each time means that another
// writer got through, and a task has only a handful of them at once.
const changeTries = 20

// Change is the one way to write a record: it reads the record of the task that
// of names, or starts one, lets fn change it and saves it. When somebody else
// saved it in between, fn runs again on what they saved, so neither change is
// lost; fn must not do anything else. What became of its commits is kept with it. fn returns false when there is nothing to
// save. Change returns the record as it is now and whether it was saved.
func Change(ctx context.Context, st Storage, of *model.Delivery, fn func(*model.Delivery) bool) (d *model.Delivery, saved bool, err error) {
	for range changeTries {
		d, err = st.Find(ctx, of.TaskID)
		if errors.Is(err, ErrNotFound) {
			d, err = &model.Delivery{TaskID: of.TaskID, TaskKey: of.TaskKey, ProjectID: of.ProjectID}, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("load delivery of %s: %w", of.TaskKey, err)
		}
		if !d.Apply(utc.Now(), fn) {
			return d, false, nil
		}
		if err = st.Save(ctx, d); err == nil {
			return d, true, nil
		}
		if !errors.Is(err, ErrStale) {
			break
		}
	}
	return nil, false, fmt.Errorf("save delivery of %s: %w", of.TaskKey, err)
}
