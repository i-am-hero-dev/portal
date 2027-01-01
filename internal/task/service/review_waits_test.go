package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// sideBySide answers a read of the waits only when the other one has begun as well.
type sideBySide struct {
	task.CommentStorage
	task.CommitStates
	verdicts, pulls       chan struct{}
	verdictsErr, pullsErr error
}

func (s *sideBySide) FindReviewVerdicts(ctx context.Context, _ []bson.ObjectID) ([]*model.Comment, error) {
	close(s.verdicts)
	if s.verdictsErr != nil {
		return nil, s.verdictsErr
	}
	select {
	case <-s.pulls:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *sideBySide) OpenPulls(ctx context.Context, _ []bson.ObjectID) (map[bson.ObjectID][]task.OpenPull, error) {
	close(s.pulls)
	if s.pullsErr != nil {
		return nil, s.pullsErr
	}
	select {
	case <-s.verdicts:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type waitTasks struct {
	task.Storage
	asked int
}

func (w *waitTasks) FindWaitFields(context.Context, []bson.ObjectID, []bson.ObjectID) ([]*model.Task, error) {
	w.asked++
	return nil, nil
}

func (w *waitTasks) FindTaskStates(context.Context, []string, []bson.ObjectID) ([]*model.Task, error) {
	return nil, nil
}

// The verdicts and the pull requests are read at the same time, and an error of either
// read is the answer.
func TestReadWaits_VerdictsAndPullsSideBySide(t *testing.T) {
	broken := errors.New("the read failed")
	for name, tc := range map[string]struct{ verdicts, pulls error }{
		"both answer": {}, "the verdicts fail": {verdicts: broken}, "the pull requests fail": {pulls: broken},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			both := &sideBySide{verdicts: make(chan struct{}), pulls: make(chan struct{}), verdictsErr: tc.verdicts, pullsErr: tc.pulls}
			tasks := &waitTasks{}
			s := &CommentServiceImpl{storage: both, taskStorage: tasks, commits: both}
			_, err := s.readWaits(ctx, []*model.Task{{ID: bson.NewObjectID(), Status: model.StatusReview}})
			if tc.verdicts != nil || tc.pulls != nil {
				require.ErrorIs(t, err, broken)
				assert.Zero(t, tasks.asked)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, tasks.asked)
		})
	}
}
