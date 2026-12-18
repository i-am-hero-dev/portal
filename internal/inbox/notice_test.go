package inbox

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmocks "iamhero.dev/internal/task/mocks"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func asActor(t actor.Type) context.Context {
	return actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "x", Type: t, Name: "x"})
}

// A notice the system wrote for the owner (the review digest) is shown to a
// person and hidden from an agent in every action: a session cannot list it,
// turn it into a task, file it into a task, edit it or throw it away.
func TestNotice_AgentsNeverSeeOrActOnIt(t *testing.T) {
	idea := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "buy milk", Status: thoughtmodel.StatusRaw}
	notice := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "Task review digest", Status: thoughtmodel.StatusRaw, Tags: []string{thoughtmodel.TagNotice}}
	thoughts := thoughtmocks.NewService(t)
	thoughts.EXPECT().ListInbox(mock.Anything).Return([]*thoughtmodel.Thought{notice, idea}, nil)
	thoughts.EXPECT().GetByID(mock.Anything, notice.ID.Hex()).Return(notice, nil)
	svc, err := New(thoughts, taskmocks.NewService(t), zap.NewNop())
	require.NoError(t, err)
	svc.SetComments(&noteRec{})

	agent, owner := asActor(actor.TypeAgent), asActor(actor.TypeUser)
	got, err := svc.List(agent)
	require.NoError(t, err)
	require.Equal(t, []*thoughtmodel.Thought{idea}, got, "an agent sees only the ideas")
	got, err = svc.List(owner)
	require.NoError(t, err)
	require.Len(t, got, 2, "the owner sees the notice too")

	id := notice.ID.Hex()
	_, err = svc.Process(agent, id, &ProcessInput{ProjectID: "p"})
	require.Equal(t, 404, errx.HTTPStatus(err))
	_, err = svc.AddToTask(agent, id, "X-1")
	require.Equal(t, 404, errx.HTTPStatus(err))
	_, err = svc.Edit(agent, id, "changed")
	require.Equal(t, 404, errx.HTTPStatus(err))
	require.Equal(t, 404, errx.HTTPStatus(svc.Discard(agent, id)))
}
