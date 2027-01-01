package automerge

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ofPR are the task's record and, with it, those of all tasks with the pull request of in. All
// is in the order of the task ids, so that every one of these tasks reads the same first entry.
func (a *Activity) ofPR(ctx context.Context, t *taskmodel.Task, in Input) (own *model.Delivery, all []model.Delivery, err error) {
	if own, err = a.record(ctx, t); err != nil {
		return nil, nil, err
	}
	found, err := a.Records.WithPR(ctx, t.ProjectID, in.PR)
	if err != nil {
		return nil, nil, fmt.Errorf("read the other tasks of the pull request: %w", err)
	}
	all = []model.Delivery{*own}
	for i := range found {
		if found[i].TaskID != t.ID && slices.ContainsFunc(found[i].PRs, func(p model.PR) bool { //nolint:gocritic // a handful
			return p.Number == in.PR && strings.EqualFold(p.Repo, in.Repo)
		}) {
			all = append(all, found[i])
		}
	}
	slices.SortFunc(all, func(x, y model.Delivery) int { return bytes.Compare(x.TaskID[:], y.TaskID[:]) }) //nolint:gocritic // as above
	return own, all, nil
}

// keeperOf is the record that the second run of try is written on: the one that has it, else
// that of the oldest task, so that all tasks of the pull request write the same one.
func keeperOf(all []model.Delivery, try *model.Rerun) *model.Delivery {
	for i := range all {
		if all[i].RerunOf(try) != nil {
			return &all[i]
		}
	}
	return &all[0]
}
