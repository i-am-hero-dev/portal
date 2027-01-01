package taskread_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// settled is the task after a back whose text was changed an hour ago.
func (r *rig) settled() {
	r.task.Reading = r.read(model.ReadingBack)
	r.task.Description, r.task.UpdatedAt = "the points are settled", utc.Now().Add(-time.Hour)
}

func (r *rig) readBefore() {
	r.readings.EXPECT().ReadBefore(mock.Anything, r.task.ProjectID).RunAndReturn(func(context.Context, bson.ObjectID) ([]model.Task, error) {
		return []model.Task{*r.task}, nil
	})
}

// A changed text is read again once it was left alone for two minutes, and only then.
func TestReadAgain_Starts(t *testing.T) {
	r := newRig(t)
	r.settled()
	r.readBefore()
	hosted := mocks.NewHosted(t)
	var id bson.ObjectID
	var session string
	r.readings.EXPECT().StartReading(mock.Anything, mock.Anything, mock.Anything, mock.Anything, time.Duration(0)).
		Run(func(_ context.Context, x *model.Task, i bson.ObjectID, s string, _ time.Duration) {
			assert.Contains(t, x.TextToRead(), "the points are settled")
			id, session = i, s
		}).Return(&model.Reading{}, nil).Once()
	hosted.EXPECT().Start(mock.Anything, mock.MatchedBy(func(in *runner.CommitReviewStart) bool {
		return in.Reading == id && runnermodel.CommitReviewer(in.RunID) == session && in.Task.Key == "WORK-1"
	})).Return(nil).Once()
	next, err := r.svc.ReadAgain(t.Context(), r.task.ProjectID, hosted)
	require.NoError(t, err)
	assert.Zero(t, next)

	r.task.UpdatedAt = utc.Now() // the scenarios may still follow the description
	next, err = r.svc.ReadAgain(t.Context(), r.task.ProjectID, hosted)
	require.NoError(t, err)
	assert.WithinDuration(t, r.task.UpdatedAt.Add(2*time.Minute), next, time.Second)
}

// What a reading does not start for.
func TestReadAgain_Leaves(t *testing.T) {
	for name, set := range map[string]func(r *rig){
		"the text that was read": func(r *rig) { r.task.Description = "the scope" },
		"a reading that runs":    func(r *rig) { r.task.Reading.Outcome = "" },
		"a saved answer":         func(r *rig) { r.task.Reading.Answer = &model.ReadingAnswer{} },
		"nobody could read":      func(r *rig) { r.task.Reading.NoReader = true },
		"handed out already":     func(r *rig) { r.task.FirstHandOut = &model.HandedOut{} },
		"parked":                 func(r *rig) { r.task.Status = model.StatusSomeday },
		"its tier asks for none": func(r *rig) {
			r.task.Reading.Outcome, r.task.Tier = model.ReadingReady, predicted("fix", false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.settled()
			set(r)
			r.readBefore()
			next, err := r.svc.ReadAgain(t.Context(), r.task.ProjectID, mocks.NewHosted(t))
			require.NoError(t, err)
			assert.Zero(t, next)
		})
	}
}

// Of two looks the slower one has nothing to report, a failure is told, and a reader that
// cannot start leaves why on the task.
func TestReadAgain_Refusals(t *testing.T) {
	start := func(r *rig, err error) {
		r.readings.EXPECT().StartReading(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&model.Reading{}, err).Once()
	}
	t.Run("another look was faster", func(t *testing.T) {
		r := newRig(t)
		r.settled()
		r.readBefore()
		start(r, task.ErrHandoffChanged)
		_, err := r.svc.ReadAgain(t.Context(), r.task.ProjectID, mocks.NewHosted(t))
		require.NoError(t, err)
	})
	t.Run("the store is away", func(t *testing.T) {
		r := newRig(t)
		r.settled()
		r.readBefore()
		away := errors.New("away")
		start(r, away)
		_, err := r.svc.ReadAgain(t.Context(), r.task.ProjectID, mocks.NewHosted(t))
		require.ErrorIs(t, err, away)
		assert.ErrorContains(t, err, "read WORK-1 again")
	})
	t.Run("no computer is on", func(t *testing.T) {
		r := newRig(t)
		r.settled()
		r.readBefore()
		start(r, nil)
		hosted := mocks.NewHosted(t)
		hosted.EXPECT().Start(mock.Anything, mock.Anything).Return(errx.Conflict("no computer of yours is on")).Once()
		r.readings.EXPECT().EndReading(mock.Anything, r.task.ID, mock.Anything, "no computer of yours is on", true).Return(nil).Once()
		_, err := r.svc.ReadAgain(t.Context(), r.task.ProjectID, hosted)
		require.NoError(t, err)
	})
}
