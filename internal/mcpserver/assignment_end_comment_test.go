package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A refusal keeps the newest comment of the refusing session since it got the task.
func TestSaidByRefuser(t *testing.T) {
	got := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Assignment: &taskmodel.Assignment{SessionID: "s", AssignedAt: got}}
	comment := func(author string, at time.Duration) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: author, CreatedAt: got.Add(at)}
	}
	why := comment("key#s", time.Minute)
	// The last one is of the caller, who is not the assigned session.
	all := []*taskmodel.Comment{comment("key#s", -time.Minute), why, comment("key#other", 2*time.Minute), comment("owner-token", 3*time.Minute)}
	comments := mocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, task.ID.Hex()).Return(all, nil)
	sessions := eventmocks.NewSessionList(t)
	sessions.EXPECT().GetSession(mock.Anything, "s").Return(&eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "s"}}, nil).Once()
	s := &Server{cfg: Config{Comments: comments, Sessions: sessions}}
	ctx := actor.Set(context.Background(), actor.Actor{ID: "owner-token"})
	id, err := s.saidByRefuser(ctx, task, "s")
	require.NoError(t, err)
	assert.Equal(t, &why.ID, id)
	id, err = s.saidByRefuser(context.Background(), task, "other")
	require.NoError(t, err)
	assert.Nil(t, id, "not the assigned one")
}
