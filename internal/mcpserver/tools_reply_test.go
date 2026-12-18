package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type replyMessenger struct {
	SessionMessenger
	replies []string
}

func (r *replyMessenger) ReplyAndForward(_ context.Context, sid, text, _ string) (*agentmsg.Message, error) {
	r.replies = append(r.replies, text)
	return &agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid}, nil
}

type replyTasks struct {
	task.Service
	t *taskmodel.Task
}

func (r replyTasks) GetByKey(context.Context, string) (*taskmodel.Task, error) { return r.t, nil }

type replyComments struct {
	task.CommentService
	bodies, types []string
}

func (r *replyComments) CreateTyped(_ context.Context, _, body, typ string) (*taskmodel.Comment, error) {
	r.bodies, r.types = append(r.bodies, body), append(r.types, typ)
	return &taskmodel.Comment{ID: bson.NewObjectID()}, nil
}

// The answer to an owner's instruction goes to the session feed and, with
// task_key, also onto the task as a comment.
func TestReplyToOwner_TaskKeyAlsoCommentsOnTheTask(t *testing.T) {
	msgs, comments := &replyMessenger{}, &replyComments{}
	s := &Server{cfg: Config{SessionMessages: msgs, Comments: comments, Tasks: replyTasks{t: &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}}}}

	_, out, err := s.replyToOwner(context.Background(), nil, ReplyToOwnerIn{SessionID: "s1", Text: "tests pass", TaskKey: "HERO-9"})
	require.NoError(t, err)
	assert.Equal(t, []string{"tests pass"}, msgs.replies, "the session feed still gets the reply")
	require.Len(t, comments.bodies, 1)
	assert.Contains(t, comments.bodies[0], "tests pass")
	assert.Equal(t, taskmodel.CommentNote, comments.types[0])
	assert.NotEmpty(t, out.CommentID)
}

func TestReplyToOwner_WithoutTaskKeyWritesNoComment(t *testing.T) {
	msgs, comments := &replyMessenger{}, &replyComments{}
	s := &Server{cfg: Config{SessionMessages: msgs, Comments: comments}}
	_, out, err := s.replyToOwner(context.Background(), nil, ReplyToOwnerIn{SessionID: "s1", Text: "ok"})
	require.NoError(t, err)
	assert.Empty(t, comments.bodies)
	assert.Empty(t, out.CommentID)
}
