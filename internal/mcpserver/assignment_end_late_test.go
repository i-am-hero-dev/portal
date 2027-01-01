package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
)

// The assignment is replaced while the comment of the refusal is looked up: the refusal is
// written for the one that was read, with its comment, and the newer one is not touched.
func TestWithdraw_AssignmentReplacedDuringTheCommentLookup(t *testing.T) {
	got := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	id := bson.NewObjectID()
	held := func() *taskmodel.Task {
		return &taskmodel.Task{ID: id, Key: "DEMO-1", Assignment: &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s", AssignedAt: got}}
	}
	read, newer := held(), held()
	stored := read
	why := &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "key#s", CreatedAt: got.Add(time.Minute)}

	comments := mocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, id.Hex()).RunAndReturn(func(context.Context, string) ([]*taskmodel.Comment, error) {
		stored = newer
		return []*taskmodel.Comment{why}, nil
	})
	sessions := eventmocks.NewSessionList(t)
	sessions.EXPECT().GetSession(mock.Anything, "s").Return(&eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "s"}}, nil)
	store := mocks.NewHandoffStorage(t)
	store.EXPECT().FindByID(mock.Anything, id).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return stored, nil
	}).Maybe()
	store.EXPECT().RefuseAssignment(mock.Anything, id, read.Assignment.ID, &why.ID, mock.Anything).Return(false, nil).Once()

	s := &Server{cfg: Config{Comments: comments, Sessions: sessions, Handoffs: service.NewHandoffService(store, nil, nil, nil, zap.NewNop())}}
	ctx := actor.Set(context.Background(), actor.Actor{ID: "owner-token"})
	require.ErrorIs(t, s.withdraw(ctx, read, "s"), task.ErrHandoffChanged)
}
