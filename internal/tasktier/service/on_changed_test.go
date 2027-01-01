package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/internal/tasktier/service/mocks"
	"iamhero.dev/pkg/actor"
)

func TestOnChanged_HearsOfEveryWrittenTier(t *testing.T) {
	svc, _, task, _ := newValueSvc(t, "o/r")
	var told []bson.ObjectID
	svc.OnChanged(func(_ context.Context, id bson.ObjectID) { told = append(told, id) })
	a := tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}, SHAs: []string{"abc"}}
	require.NoError(t, svc.RecordActual(ctxAs(actor.TypeSystem), task, a, "review"))
	require.NoError(t, svc.RecordActual(ctxAs(actor.TypeSystem), task, a, "review")) // nothing new is written
	require.NoError(t, svc.SetOwner(ctxAs(actor.TypeUser), task, "fix", ""))
	assert.Equal(t, []bson.ObjectID{task.ID, task.ID}, told)
}

// The hand-over's read and the prediction are the writes that happen in production.
func TestOnChanged_HearsOfTheDiffAndThePrediction(t *testing.T) {
	svc, tasks, task, sets := newValueSvc(t, "acme/shop")
	heard := 0
	svc.OnChanged(func(context.Context, bson.ObjectID) { heard++ })
	handOver(t, svc, tasks, task, "g1")
	before := heard
	ok, err := svc.RecordDiff(ctxAs(actor.TypeSystem), task, "g1", tasktier.Diff{NoCode: true}, "moved to review")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, before+1, heard)

	writer := mocks.NewPredictedWriter(t)
	guarded, err := service.New(service.Config{Sets: sets, Reads: noReads(t), Repos: repoName(t, "acme/shop"), Logger: zap.NewNop(), Tasks: struct {
		tasktier.TaskWriter
		service.PredictedWriter
	}{tasks, writer}})
	require.NoError(t, err)
	guarded.OnChanged(func(context.Context, bson.ObjectID) { heard++ })
	writer.EXPECT().ApplyPredictedIfNewer(mock.Anything, task.ID, "g2", mock.Anything).Return(true, nil).Once()
	wrote, err := guarded.RecordPredictedGen(ctxAs(actor.TypeSystem), task, "g2", "fix", "small")
	require.NoError(t, err)
	require.True(t, wrote)
	assert.Equal(t, before+2, heard)
}
