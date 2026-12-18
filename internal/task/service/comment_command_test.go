package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Only the owner writes a "command" comment: from an agent or the system it
// would pass a note off as the owner's instruction.
func TestCommentService_CreateTyped_CommandIsOwnerOnly(t *testing.T) {
	taskOID := bson.NewObjectID()
	ts := &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: taskOID}, nil
	}}
	cs := &mockCommentStorage{createFn: func(_ context.Context, c *taskmodel.Comment) error { c.ID = bson.NewObjectID(); return nil }}
	svc, _ := newCommentTestService(t, cs, ts)
	base := commentTestCtx()

	c, err := svc.CreateTyped(actor.Set(base, actor.Actor{ID: "u1", Type: actor.TypeUser}), taskOID.Hex(), "run the tests", taskmodel.CommentCommand)
	require.NoError(t, err)
	require.Equal(t, taskmodel.CommentCommand, c.Type)

	for _, a := range []actor.Actor{{ID: "tok", Type: actor.TypeAgent, Name: "Claude"}, {ID: "sys", Type: actor.TypeSystem}} {
		_, err = svc.CreateTyped(actor.Set(base, a), taskOID.Hex(), "run the tests", taskmodel.CommentCommand)
		var de *errx.Error
		require.ErrorAs(t, err, &de)
		require.Equal(t, errx.KindForbidden, de.Kind())
	}
}
