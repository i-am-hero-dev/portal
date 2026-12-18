package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Two sessions of one token ("<token>#A", "<token>#B") are two holders:
// session B's claim_task on a task session A holds is refused as claimed,
// and the claim names session A. The fake storage keeps the real rule:
// a claim is taken when free or held by the same actor id.
func TestTaskService_Claim_SecondSessionOfOneTokenIsRefused(t *testing.T) {
	id := bson.NewObjectID()
	var held *taskmodel.Claim
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "HERO-1", Status: "todo", Claim: held}, nil
		},
		setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
			if held != nil && held.ActorID != c.ActorID {
				return false, nil
			}
			held = c
			return true, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	as := func(session string) context.Context {
		return actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#" + session, Type: actor.TypeAgent, Name: "MCP · key tok · session " + session})
	}

	_, err := svc.Claim(as("A"), id.Hex(), 0)
	require.NoError(t, err)
	require.Equal(t, "tok#A", held.ActorID)
	require.Equal(t, "MCP · key tok · session A", held.ActorName, "the claim names session A")

	_, err = svc.Claim(as("B"), id.Hex(), 0)
	require.ErrorIs(t, err, task.ErrTaskClaimed, "session B cannot take session A's task")
	require.Equal(t, "tok#A", held.ActorID)

	_, err = svc.Claim(as("A"), id.Hex(), 0)
	require.NoError(t, err, "session A renews its own claim")
}
