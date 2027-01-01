package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// AskOnce makes the id of the question from the id of the comment it is about, so
// the database lets only one caller store it. A question that was deleted is asked
// again, under the id made from the deleted one.
func (s *CommentServiceImpl) AskOnce(ctx context.Context, taskID string, about bson.ObjectID, body string) (*model.Comment, error) {
	for id := model.QuestionID(about); ; id = model.QuestionID(id) {
		c, err := s.createCommentAs(ctx, id, taskID, body, model.CommentDecision, nil, nil)
		if !errors.Is(err, task.ErrCommentExists) {
			return c, err
		}
		c, err = s.storage.FindByID(ctx, id)
		if !errors.Is(err, task.ErrCommentNotFound) {
			return c, err
		}
	}
}

// CreateWithID is CreateTyped for a caller that chose the id: the same comment sent
// again is refused with task.ErrCommentExists and not written twice.
func (s *CommentServiceImpl) CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*model.Comment, error) {
	if id.IsZero() || !model.IsValidCommentType(commentType) || commentType == model.CommentReport || commentType == model.CommentCommand {
		return nil, task.ErrInvalidCommentType
	}
	return s.createCommentAs(ctx, id, taskID, body, commentType, nil, nil)
}
