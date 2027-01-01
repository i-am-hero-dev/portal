package service_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg/mocks"
	"iamhero.dev/internal/agentmsg/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type keyTasks struct{ fbTasks }

func (k keyTasks) FindByKey(context.Context, string) (*taskmodel.Task, error) { return k.t, nil }

// The messages of a claimed task are read by the agents of the person who
// holds it, also with a newer key, and by no other member's.
func TestSharedTenant_TaskMessagesAreTheHoldersPersons(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-9", Claim: &taskmodel.Claim{ActorID: "key1", OwnerID: "bob", ExpiresAt: utc.Now().Add(time.Hour)}}
	var acked []bson.ObjectID
	store := mocks.NewStorage(t)
	store.EXPECT().Ack(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, tasks, _ []bson.ObjectID, _ time.Time) { acked = append(acked, tasks...) }).Return(1, nil)
	svc, err := service.New(service.Config{Storage: store, Tasks: keyTasks{fbTasks{t: tk}}, Logger: zap.NewNop()})
	require.NoError(t, err)
	agent := func(who, key string) context.Context {
		ctx := actor.Set(tenant.Set(context.Background(), "team"), actor.Actor{ID: key, Type: actor.TypeAgent})
		return actor.WithOwner(ctx, who)
	}
	id := []string{bson.NewObjectID().Hex()}

	_, err = svc.AckForCaller(agent("bob", "key2"), "DEMO-9", id)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{tk.ID}, acked)

	_, err = svc.AckForCaller(agent("carol", "key3"), "DEMO-9", id)
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, errx.HTTPStatus(err))
	assert.Len(t, acked, 1)
}
