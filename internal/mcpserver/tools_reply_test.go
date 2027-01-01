package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// replies expects one answer to the owner and keeps its text.
func replies(t *testing.T, got *[]string) *mocks.SessionMessenger {
	m := mocks.NewSessionMessenger(t)
	m.EXPECT().ReplyAndForward(mock.Anything, "s1", mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, sid, text, _ string) (*agentmsg.Message, error) {
		*got = append(*got, text)
		return &agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid}, nil
	}).Once()
	return m
}

// The answer to an owner's instruction goes to the session feed and, with
// task_key, also onto the task as a comment.
func TestReplyToOwner_TaskKeyAlsoCommentsOnTheTask(t *testing.T) {
	var sent, bodies, types []string
	msgs, comments := replies(t, &sent), taskmocks.NewCommentService(t)
	comments.EXPECT().CreateTyped(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _, body, typ string) (*taskmodel.Comment, error) {
		bodies, types = append(bodies, body), append(types, typ)
		return &taskmodel.Comment{ID: bson.NewObjectID()}, nil
	}).Once()
	s := mcpserver.Bare(&mcpserver.Config{SessionMessages: msgs, Comments: comments, Tasks: mcpserver.OneTask(t, &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"})})

	_, out, err := mcpserver.ReplyToOwner(s, context.Background(), nil, mcpserver.ReplyToOwnerIn{SessionID: "s1", Text: "tests pass", TaskKey: "HERO-9"})
	require.NoError(t, err)
	assert.Equal(t, []string{"tests pass"}, sent, "the session feed still gets the reply")
	require.Len(t, bodies, 1)
	assert.Contains(t, bodies[0], "tests pass")
	assert.Equal(t, taskmodel.CommentNote, types[0])
	assert.NotEmpty(t, out.CommentID)
}

func TestReplyToOwner_WithoutTaskKeyWritesNoComment(t *testing.T) {
	var sent []string
	msgs, comments := replies(t, &sent), taskmocks.NewCommentService(t)
	s := mcpserver.Bare(&mcpserver.Config{SessionMessages: msgs, Comments: comments})
	_, out, err := mcpserver.ReplyToOwner(s, context.Background(), nil, mcpserver.ReplyToOwnerIn{SessionID: "s1", Text: "ok"})
	require.NoError(t, err)
	assert.Empty(t, out.CommentID)
}
