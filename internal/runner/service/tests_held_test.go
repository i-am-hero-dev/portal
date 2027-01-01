package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

func TestHello_SinceWhenTestJobsAreHeld(t *testing.T) {
	start := utc.Now()
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	r := &model.Runner{ID: bson.NewObjectID(), TenantID: "acme"}
	now := start
	runners := mocks.NewStorage(t)
	runners.EXPECT().Touch(mock.Anything, r.ID, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, st *model.Status, at time.Time) error {
		r.Status, r.LastSeenAt = *st, &at
		return nil
	})
	s := &Service{cfg: Config{Storage: runners, Log: zap.NewNop()}, timeFn: func() time.Time { return now }}
	for _, c := range []struct {
		at    int
		says  string
		keeps string
		since int // -1: not held
	}{
		{0, "", "", -1},
		{1, model.HeldByDisk, model.HeldByDisk, 1},
		{2, model.HeldByDisk, model.HeldByDisk, 1},
		{3, model.HeldByJob, model.HeldByJob, 1},
		{4, "<b>moon</b>", "other", 1},
		{5, "", "", -1},
		{6, model.HeldByRestart, model.HeldByRestart, 6},
		{16, model.HeldByDisk, model.HeldByDisk, 6},  // a restart of the runner
		{27, model.HeldByDisk, model.HeldByDisk, 27}, // it was asleep
	} {
		now = at(c.at)
		wrong := at(-900) // a machine cannot say since when
		require.NoError(t, s.Hello(t.Context(), r, &model.Status{TestJobs: true, TestsHeld: c.says, TestsHeldSince: &wrong}))
		assert.Equal(t, c.keeps, r.Status.TestsHeld, c.at)
		if c.since < 0 {
			assert.Nil(t, r.Status.TestsHeldSince, c.at)
			continue
		}
		require.NotNil(t, r.Status.TestsHeldSince, c.at)
		assert.Equal(t, at(c.since), *r.Status.TestsHeldSince, c.at)
	}
}
