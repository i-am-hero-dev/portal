package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// The entries that reach the storage name the person: a link added and removed, and a source.
func TestHistory_LinkAndSourceWritesKeepThePerson(t *testing.T) {
	stop := errx.NotFound("stop after the write")
	ctx := actor.WithOwner(actor.Set(testCtx(), actor.Actor{ID: "bob", Type: actor.TypeUser}), "bob")
	byBob := mock.MatchedBy(func(c model.LinkChange) bool { return c.ByID == "bob" })
	store := mocks.NewStorage(t)
	store.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&model.Task{}, nil)
	store.EXPECT().AddLink(mock.Anything, mock.Anything, mock.Anything, byBob).Return(stop).Once()
	store.EXPECT().RemoveLink(mock.Anything, mock.Anything, mock.Anything, byBob).Return(stop).Once()
	s := &TaskService{storage: store}
	id := bson.NewObjectID().Hex()

	_, err := s.AddLink(ctx, id, model.Link{URL: "https://example.com/spec"})
	require.ErrorIs(t, err, stop)
	_, err = s.RemoveLink(ctx, id, "https://example.com/spec")
	require.ErrorIs(t, err, stop)

	tk := &model.Task{}
	require.NoError(t, applySource(ctx, tk, &task.UpdateInput{Source: &model.Source{Title: "sync"}}))
	require.Len(t, tk.PendingLinkLog, 1)
	assert.Equal(t, "bob", tk.PendingLinkLog[0].ByID)
}

func TestHistory_AVerdictKeepsThePerson(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1"}}}
	svc, mem := newScenarioFixture(t, tk)
	ctx := actor.WithOwner(testCtx(), "bob")

	_, err := svc.SetVerdict(ctx, tk.ID.Hex(), model.ScenarioRevs{}, "S1", model.VerdictAccepted, "")

	require.NoError(t, err)
	require.Len(t, mem.t.ScenarioHistory, 1)
	assert.Equal(t, "bob", mem.t.ScenarioHistory[0].ByID)
}
