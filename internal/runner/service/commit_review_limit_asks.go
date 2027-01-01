package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// AskOnComment asks the question of the limit as soon as the back that fills it is stored.
// It handles a new comment and a verdict whose commit was named later; find reads the task of the event.
func (s *CommitReviews) AskOnComment(find func(context.Context, bson.ObjectID) (*taskmodel.Task, error)) func(context.Context, *eventmodel.Event) error {
	return func(ctx context.Context, e *eventmodel.Event) error {
		var c struct {
			TaskID string `json:"taskID"`
			Type   string `json:"type"`
		}
		if err := json.Unmarshal(e.Data, &c); err != nil {
			return fmt.Errorf("read the comment of an event: %w", err)
		}
		id, notID := bson.ObjectIDFromHex(c.TaskID)
		if notID != nil || e.TenantID == "" || c.Type != taskmodel.CommentReview {
			return nil //nolint:nilerr // an event about no review of a task asks nothing
		}
		ctx = tenant.Set(ctx, e.TenantID)
		// The bus drops an event whose handler fails, so it is tried again here.
		var err error
		for try := range askTries {
			time.Sleep(time.Duration(try) * askPause)
			if err = s.askIfLimited(ctx, id, find, try < askTries-1); err == nil {
				return nil
			}
		}
		return err
	}
}

const (
	askTries = 5
	askPause = 200 * time.Millisecond
)

// errScenariosPending makes the question wait for the scenarios of the back it follows.
var errScenariosPending = errors.New("the scenarios of the newest back are not on the task yet")

func (s *CommitReviews) askIfLimited(ctx context.Context, id bson.ObjectID, find func(context.Context, bson.ObjectID) (*taskmodel.Task, error), wait bool) error {
	t, err := find(ctx, id)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the task of a review: %w", err)
	}
	// Its count of added scenarios is written once: the last try asks also when an insert failed.
	if wait {
		pending, perr := s.scenariosPending(ctx, t)
		if perr != nil {
			return perr
		}
		if pending {
			return errScenariosPending
		}
	}
	var limited *reaction.NotNow // the question is there now
	if err = s.LimitOfBacks(ctx, t); errors.As(err, &limited) {
		return nil
	}
	return err
}

// scenariosPending reports whether the limit is about to be asked for a back whose
// scenarios are still on their way to the task.
func (s *CommitReviews) scenariosPending(ctx context.Context, t *taskmodel.Task) (bool, error) {
	if t.WorkStatus() == taskmodel.StatusDone {
		return false, nil
	}
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("load the comments of %s: %w", t.Key, err)
	}
	backs, ask := t.LimitedBacks(comments, t.Prompts().Agreed(comments, t.Questions), s.Now())
	return backs != nil && ask == nil && t.LacksScenarios(backs[len(backs)-1].Review), nil
}
