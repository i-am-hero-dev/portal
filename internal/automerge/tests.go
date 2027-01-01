package automerge

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// TestedTasks is what the look at the tests of a task does with it.
type TestedTasks struct {
	ServiceTasks
	Once interface {
		CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*taskmodel.Comment, error)
	}
}

var _ testtrain.Tasks = TestedTasks{}

// CommentTests says how a job went. A comment with this id that is there already stays.
func (s TestedTasks) CommentTests(ctx context.Context, taskID, id bson.ObjectID, body string) error {
	if _, err := s.Once.CreateWithID(ctx, id, taskID.Hex(), body, taskmodel.CommentTests); err != nil && !errors.Is(err, taskdomain.ErrCommentExists) {
		return err
	}
	return nil
}

// MoveStatusWhile is MoveStatus that also asks still, right before each try of the write.
func (s TestedTasks) MoveStatusWhile(ctx context.Context, seen *taskmodel.Task, to string, still func(context.Context) (bool, error)) (moved bool, err error) {
	return s.moveWhile(ctx, seen, &taskdomain.UpdateInput{Status: &to}, still)
}
