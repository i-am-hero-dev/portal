package automerge

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// once refuses an id that it has, as the database does.
type once struct {
	ids   map[bson.ObjectID]string
	fails error
}

func (o *once) CreateWithID(_ context.Context, id bson.ObjectID, taskID, _, commentType string) (*taskmodel.Comment, error) {
	if _, had := o.ids[id]; had {
		return nil, taskdomain.ErrCommentExists
	}
	if o.fails == nil {
		o.ids[id] = taskID + " " + commentType
	}
	return nil, o.fails
}

func TestCommentTests_Once(t *testing.T) {
	o := &once{ids: map[bson.ObjectID]string{}}
	s := TestedTasks{Once: o}
	task, id := bson.NewObjectID(), bson.NewObjectID()
	for range 2 {
		require.NoError(t, s.CommentTests(t.Context(), task, id, "**Tests browser failed**"))
	}
	assert.Equal(t, map[bson.ObjectID]string{id: task.Hex() + " tests"}, o.ids)
	o.fails = errors.New("the database is away")
	require.ErrorIs(t, s.CommentTests(t.Context(), task, bson.NewObjectID(), "x"), o.fails)
}

// The commit is replaced after the caller read the task: asked right before the write.
func TestMoveStatusWhile(t *testing.T) {
	const review, work = taskmodel.StatusReview, taskmodel.StatusInProgress
	away := errors.New("the database is away")
	for name, c := range map[string]struct {
		still bool
		err   error
		want  string
	}{"it counts": {true, nil, work}, "it was replaced": {false, nil, review}, "nobody knows": {true, away, review}} {
		tasks := &racingTasks{t: taskmodel.Task{ID: bson.NewObjectID(), Status: review}}
		seen := tasks.t
		moved, err := TestedTasks{ServiceTasks: ServiceTasks{Tasks: tasks}}.MoveStatusWhile(t.Context(), &seen, work, func(context.Context) (bool, error) { return c.still, c.err })
		require.ErrorIs(t, err, c.err, name)
		assert.Equal(t, c.want == work, moved, name)
		assert.Equal(t, c.want, tasks.t.Status, name)
	}
}
