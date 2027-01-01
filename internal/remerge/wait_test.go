package remerge_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/remerge"
	"iamhero.dev/internal/remerge/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

const merge = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"

func TestWaiter_Of(t *testing.T) {
	waiting := &remerge.Job{ID: bson.NewObjectID(), State: remerge.Waiting}
	done := &remerge.Job{ID: waiting.ID, State: remerge.Done, Outcome: proto.ResolutionPatch, Patch: "diff"}
	task := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "acme"}
	of := func(jobs *mocks.Wanted, limit time.Duration) (string, string) {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		return (&remerge.Waiter{Jobs: jobs, Every: time.Millisecond}).Of(ctx, task, "", "Acme/Shop", merge)
	}

	jobs := mocks.NewWanted(t)
	jobs.EXPECT().Want(mock.Anything, mock.MatchedBy(func(j *remerge.Job) bool {
		return j.Repo == "acme/shop" && j.OwnerID == "acme" && j.TaskID == task.ID
	})).Return(waiting, nil)
	jobs.EXPECT().Get(mock.Anything, "acme", waiting.ID).Return(done, nil).Once()
	outcome, patch := of(jobs, time.Minute)
	assert.Equal(t, []string{proto.ResolutionPatch, "diff"}, []string{outcome, patch})

	silent := mocks.NewWanted(t)
	silent.EXPECT().Want(mock.Anything, mock.Anything).Return(waiting, nil)
	silent.EXPECT().Get(mock.Anything, "acme", waiting.ID).Return(waiting, nil).Maybe()
	outcome, patch = of(silent, 20*time.Millisecond)
	assert.Equal(t, []string{proto.ResolutionUnavailable, ""}, []string{outcome, patch}, "no machine in time")

	broken := mocks.NewWanted(t)
	broken.EXPECT().Want(mock.Anything, mock.Anything).Return(nil, errors.New("down"))
	outcome, _ = of(broken, time.Minute)
	assert.Equal(t, proto.ResolutionUnavailable, outcome)
}

func TestService_TakesOnlyAWholeReport(t *testing.T) {
	jobs, rn, id := mocks.NewQueue(t), &model.Runner{}, bson.NewObjectID()
	s := &remerge.Service{Jobs: jobs}
	for name, bad := range map[string]proto.ResolutionReport{
		"an empty patch":    {Outcome: proto.ResolutionPatch},
		"too long a patch":  {Outcome: proto.ResolutionPatch, Patch: string(make([]byte, proto.MaxResolution+1))},
		"a patch beside":    {Outcome: proto.ResolutionNone, Patch: "diff"},
		"an unknown answer": {Outcome: "ok"},
	} {
		require.Error(t, s.Report(t.Context(), rn, id.Hex(), &bad), name)
	}
	require.Error(t, s.Report(t.Context(), rn, "no-id", &proto.ResolutionReport{Outcome: proto.ResolutionNone}))

	good := &proto.ResolutionReport{Outcome: proto.ResolutionPatch, Patch: "diff"}
	jobs.EXPECT().Report(mock.Anything, rn, id, good).Return(nil).Once()
	require.NoError(t, s.Report(t.Context(), rn, id.Hex(), good))
}

// A result that comes after the wait is there for the next one who asks.
func TestWaiter_ALateResult(t *testing.T) {
	id := bson.NewObjectID()
	waiting := &remerge.Job{ID: id, State: remerge.Waiting}
	jobs := mocks.NewWanted(t)
	jobs.EXPECT().Want(mock.Anything, mock.Anything).Return(waiting, nil).Once()
	jobs.EXPECT().Want(mock.Anything, mock.Anything).Return(&remerge.Job{ID: id, State: remerge.Done, Outcome: proto.ResolutionNone}, nil).Once()
	w := &remerge.Waiter{Jobs: jobs, Every: time.Hour}
	task := &taskmodel.Task{TenantID: "acme"}
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	first, _ := w.Of(gone, task, "alice", "acme/shop", merge)
	second, _ := w.Of(t.Context(), task, "alice", "acme/shop", merge)

	assert.Equal(t, []string{proto.ResolutionUnavailable, proto.ResolutionNone}, []string{first, second})
}
