package service

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// maxMovedChecks bounds the closed checks one merge moves; open ones all move.
const maxMovedChecks = 500

// checkStorage is the part of the task storage that finds and moves checks
// links. It is asserted at call time, like the other optional parts.
type checkStorage interface {
	FindChecks(ctx context.Context, taskID bson.ObjectID, closed int) ([]*model.Task, error)
	MoveCheck(ctx context.Context, taskID bson.ObjectID, fromKey string, to model.Link, log []model.LinkChange) (bool, error)
	DropCheck(ctx context.Context, taskID bson.ObjectID, fromKey string, log model.LinkChange) error
}

// MoveChecks makes the tasks that check from check to instead, and returns how
// many do now. A link that cannot move is removed: the check task is to itself,
// already checks to, or is checked by it. Only check tasks the caller can see
// are changed.
func (s *TaskService) MoveChecks(ctx context.Context, from, to *model.Task) (int, error) {
	st, ok := s.storage.(checkStorage)
	if !ok {
		return 0, errors.New("the task storage cannot move checks links")
	}
	checks, err := st.FindChecks(ctx, from.ID, maxMovedChecks)
	if err != nil {
		return 0, err
	}
	fromKey, moved := model.ChecksKey(from.ID), 0
	for _, c := range checks {
		now, by, byID := utc.Now(), actorName(ctx), personID(ctx)
		gone := model.LinkChange{Label: from.Key, Removed: true, By: by, ByID: byID, At: now}
		back := func(l model.Link) bool { return l.Key == model.ChecksKey(c.ID) }
		done := false
		if c.ID != to.ID && !slices.ContainsFunc(to.Links, back) {
			link := model.Link{URL: to.Key, Key: model.ChecksKey(to.ID)}
			done, err = st.MoveCheck(ctx, c.ID, fromKey, link, []model.LinkChange{gone, {Label: to.Key, By: by, ByID: byID, At: now}})
			if err != nil {
				return moved, err
			}
		}
		if done {
			moved++
		} else if err := st.DropCheck(ctx, c.ID, fromKey, gone); err != nil {
			return moved, err
		}
		if _, err := s.reloadAfterLinkChange(ctx, c.ID, c.DeferUntil); err != nil {
			return moved, err
		}
	}
	return moved, nil
}
