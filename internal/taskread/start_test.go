package taskread_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Nobody reads a task that could not be handed out anyway, or that goes without a reading.
func TestStart_Refused(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(r *rig)
		want string
	}{
		"parked": {func(r *rig) { r.task.Status = model.StatusSomeday }, "is parked"},
		"waits for the PRD check": {func(r *rig) {
			r.task.PRDReview = &model.PRDReview{State: model.PRDReviewPending, At: utc.Now()}
		}, "waits for the check against the PRD"},
		"worked on":              {func(r *rig) { r.task.ClaimStarts = []model.ClaimStart{{ByID: "tok"}} }, "can be handed out without a review"},
		"its tier asks for none": {func(r *rig) { r.task.Tier = predicted("fix", false) }, "can be handed out without a review"},
		"no orchestrator":        {func(r *rig) { r.on = false }, "can be handed out without a review"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.set(r)
			_, err := r.svc.Start(t.Context(), r.task, bson.NewObjectID(), "codex-reader", 0)
			require.ErrorContains(t, err, c.want)
		})
	}
}

// A task on hold may be handed out around what it waits for, so it can be read.
func TestStart_ATaskOnHold(t *testing.T) {
	r := newRig(t)
	r.task.Status = model.StatusHold
	id, want := bson.NewObjectID(), &model.Reading{ID: bson.NewObjectID()}
	r.readings.EXPECT().StartReading(t.Context(), r.task, id, "codex-reader", time.Hour).Return(want, nil).Once()
	got, err := r.svc.Start(t.Context(), r.task, id, "codex-reader", time.Hour)
	require.NoError(t, err)
	assert.Same(t, want, got)
}

// A reader that could not start leaves why, also when the caller hung up. Only a refusal
// is told in its own words.
func TestNotStarted_KeepsWhy(t *testing.T) {
	for want, err := range map[string]error{
		"no computer of yours is on":         errx.Conflict("no computer of yours is on"),
		"the session could not be asked now": errors.New("dial: refused"),
	} {
		r := newRig(t)
		ctx, hangUp := context.WithCancel(t.Context())
		hangUp()
		id := bson.NewObjectID()
		live := mock.MatchedBy(func(c context.Context) bool { return c.Err() == nil })
		says := mock.MatchedBy(func(why string) bool { return strings.Contains(why, want) })
		r.readings.EXPECT().EndReading(live, r.task.ID, id, says, true).Return(nil).Once()
		require.NoError(t, r.svc.NotStarted(ctx, r.task, id, err))
	}
}
