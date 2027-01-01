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

// An agent writes its design as a type of its own, so a reviewer finds it by type.
func TestCommentService_CreateTyped_DesignOfAnAgent(t *testing.T) {
	taskOID := bson.NewObjectID()
	ts := &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: taskOID}, nil
	}}
	cs := &mockCommentStorage{createFn: func(_ context.Context, c *taskmodel.Comment) error { c.ID = bson.NewObjectID(); return nil }}
	svc, _ := newCommentTestService(t, cs, ts)
	agent := actor.Set(commentTestCtx(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})

	c, err := svc.CreateTyped(agent, taskOID.Hex(), "Actors: the hub, the runner", taskmodel.CommentDesign)
	require.NoError(t, err)
	require.Equal(t, "design", c.Type)
	_, err = svc.CreateTyped(agent, taskOID.Hex(), "x", "designs")
	require.ErrorContains(t, err, "decision, design, system")
}

// A result that nobody measured would pass for one.
func TestCreateTyped_OnlyTheSystemWritesTestResults(t *testing.T) {
	taskOID := bson.NewObjectID()
	ts := &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: taskOID}, nil
	}}
	cs := &mockCommentStorage{createFn: func(_ context.Context, c *taskmodel.Comment) error { c.ID = bson.NewObjectID(); return nil }}
	svc, _ := newCommentTestService(t, cs, ts)
	base := commentTestCtx()
	for kind, ok := range map[actor.Type]bool{actor.TypeSystem: true, actor.TypeAgent: false, actor.TypeUser: false} {
		_, err := svc.CreateTyped(actor.Set(base, actor.Actor{ID: "x", Type: kind}), taskOID.Hex(), "passed", taskmodel.CommentTests)
		require.Equal(t, ok, err == nil, kind)
	}
}
