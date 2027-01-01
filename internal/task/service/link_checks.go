package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
)

// resolveChecks points every checks link of a normalized list at a real task:
// its URL becomes the key of that task and its Key the lookup value. The
// storage reads with the caller's tenant and areas, so a task the caller
// cannot see is not found and the write is refused. A checks link that is
// already on the task (old) is kept as it is: resending the list must not fail
// because the target was deleted since, or is hidden from this caller.
func (s *TaskService) resolveChecks(ctx context.Context, self bson.ObjectID, old, links []model.Link) error {
	seen := map[string]bool{}
	for i := range links {
		l := &links[i]
		if l.Kind != model.LinkChecks {
			continue
		}
		known := slices.IndexFunc(old, func(o model.Link) bool { return o.Kind == model.LinkChecks && o.URL == l.URL })
		if known >= 0 && onlyOf(l.Scenarios, old[known].Scenarios) {
			l.Key = old[known].Key
		} else {
			target, err := s.checkedTask(ctx, l.URL)
			if err != nil {
				return err
			}
			if target.ID == self {
				return errx.Validation("a task cannot check itself")
			}
			back := func(o model.Link) bool { return o.Key == model.ChecksKey(self) }
			if slices.ContainsFunc(target.Links, back) {
				return errx.Validation(target.Key + " already checks this task; two tasks cannot check each other")
			}
			for _, sid := range l.Scenarios {
				if !slices.ContainsFunc(target.Scenarios, func(sc model.Scenario) bool { return sc.ID == sid }) { //nolint:gocritic // a few scenarios
					return errx.Validation(target.Key + " has no scenario " + sid)
				}
			}
			l.URL, l.Key = target.Key, model.ChecksKey(target.ID)
		}
		if seen[l.Key] {
			return errx.Validation("this task already has a checks link to " + l.URL)
		}
		seen[l.Key] = true
	}
	return nil
}

// onlyOf: every id is one of known.
func onlyOf(ids, known []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(known, id) })
}

// checkedTask finds the task by its key, its web link or its id.
func (s *TaskService) checkedTask(ctx context.Context, raw string) (*model.Task, error) {
	ref := task.CleanRef(raw)
	var t *model.Task
	var err error
	if id, idErr := bson.ObjectIDFromHex(ref); idErr == nil {
		t, err = s.storage.FindByID(ctx, id)
	} else {
		key, ok := taskkey.Normalize(ref)
		if !ok {
			return nil, errx.Validation("the url of a checks link is the key of the task it checks, e.g. DEMO-12")
		}
		t, err = s.storage.FindByKey(ctx, key)
	}
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil, errx.NotFound("the task to check was not found: " + ref)
	}
	return t, err
}

// ChecksOf returns the tasks that check this one: open ones first, by due date
// (without a date last), then the closed ones, the latest first.
func (s *LinkQueryService) ChecksOf(ctx context.Context, taskID bson.ObjectID) ([]*model.Task, error) {
	out, err := s.storage.FindChecks(ctx, taskID, task.MaxClosedChecks)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b *model.Task) int {
		ca, cb := model.IsClosed(a.Status), model.IsClosed(b.Status)
		switch {
		case ca != cb && ca:
			return 1
		case ca != cb:
			return -1
		case ca:
			return 0 // the storage returns the newest first
		}
		return compareDue(a.DueAt, b.DueAt)
	})
	return out, nil
}

func compareDue(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return a.Compare(*b)
}
