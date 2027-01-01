package inbox

import (
	"context"
	"errors"
	"strings"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Commenter adds a comment to a task (the task comment service).
type Commenter interface {
	CreateTyped(ctx context.Context, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// SetComments enables AddToTask. Optional so the constructor stays small.
func (s *Service) SetComments(c Commenter) { s.comments = c }

// AddToTask files an item into an existing task instead of a new one (the
// triage found a duplicate, HERO-315): the item's text becomes a note on
// that task and the item leaves the inbox, linked to the task.
func (s *Service) AddToTask(ctx context.Context, itemID, taskKey string) (*taskmodel.Task, error) {
	if s.comments == nil {
		return nil, errors.New("inbox: adding to a task is not enabled")
	}
	item, err := s.thoughts.GetByID(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if isAgent(ctx) && item.IsNotice() {
		return nil, errx.NotFound("inbox item not found")
	}
	if item.Status == thoughtmodel.StatusCrystallized {
		return nil, errx.Conflict("inbox item is already processed")
	}
	t, err := s.tasks.GetByKey(ctx, strings.TrimSpace(taskKey))
	if err != nil {
		return nil, err
	}
	if _, err := s.comments.CreateTyped(ctx, t.ID.Hex(), "From the inbox:\n\n"+item.Content, taskmodel.CommentNote); err != nil {
		return nil, err
	}
	if _, err := s.thoughts.CrystallizeToTask(ctx, item.ID.Hex(), t.Key); err != nil {
		// The note is on the task; leaving the item in the inbox is the safe failure.
		logctx.L(ctx, s.log).Error("mark inbox item added", zap.String("item", itemID), zap.Error(err))
	}
	return t, nil
}
