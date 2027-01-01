package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// maybeStored: the write failed and may be stored all the same, only its answer was lost. A
// write that the storage or a rule refused has a typed error.
func maybeStored(err error) bool {
	var refused *errx.Error
	return err != nil && !errors.As(err, &refused)
}

// reread is the task after a write, for the pages and sessions that are told of it. When it
// cannot be read it is last, the newest state that is known: a page only needs to hear that
// something changed, and reads the task itself.
func (s *TaskService) reread(ctx context.Context, last *model.Task) (*model.Task, error) {
	fresh, err := s.storage.FindByID(ctx, last.ID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("reload the task to tell of a write", zap.String("key", last.Key), zap.Error(err))
		return last, err
	}
	return fresh, nil
}

// foundStored adds to stored the answers of told that fresh has although their write failed.
// Their agents have to hear of them now: a second try is refused as already answered.
func foundStored(fresh *model.Task, stored, told []model.Question) []model.Question {
	for i := len(stored); i < len(told); i++ {
		if now := fresh.Question(told[i].ID); now != nil && sameAnswer(now, &told[i]) {
			stored = append(stored, told[i])
		}
	}
	return stored
}

// sameAnswer: now holds what the write of sent stores, so the answer is not another writer's.
func sameAnswer(now, sent *model.Question) bool {
	return now.AnsweredAt != nil && now.AnsweredAt.UnixMilli() == sent.AnsweredAt.UnixMilli() &&
		now.Answer == sent.Answer && now.AnsweredWith == sent.AnsweredWith && now.RecordedBy == sent.RecordedBy &&
		now.Kind == sent.Kind && slices.Equal(now.Positions, sent.Positions)
}

// partlyStored adds to the error of a failed answer which ones are on the task. A write whose
// reply was lost and that no read found may still be stored later.
func partlyStored(err error, stored, told []model.Question, of int) error {
	if len(told) > len(stored) {
		err = fmt.Errorf("whether %s is stored is not known, read the task with get_task: %w", told[len(told)-1].ID, err)
	}
	if len(stored) > 0 {
		err = fmt.Errorf("%d of %d answers are stored, up to %s: %w", len(stored), of, stored[len(stored)-1].ID, err)
	}
	return err
}
