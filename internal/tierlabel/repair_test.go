package tierlabel_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/internal/tierlabel/mocks"
)

// pass runs one sweep whose looks sync at once, at the given time.
func (w *world) pass(t *testing.T, at time.Time) (looked int) {
	t.Helper()
	records, looks := mocks.NewRecords(t), deliverymocks.NewLabelLooks(t)
	rec := *w.rec
	rec.TenantID = "alice"
	records.EXPECT().LabelTargets(mock.Anything).Return([]model.Delivery{rec}, nil)
	looks.EXPECT().Look(mock.Anything, "alice", w.task.ID).RunAndReturn(func(ctx context.Context, _ string, _ bson.ObjectID) error {
		looked++
		return w.act.Sync(ctx, w.in)
	}).Maybe()
	s := &tierlabel.Sweep{Records: records, Tasks: w.act.Tasks, Looks: looks, Now: func() time.Time { return at }}
	require.NoError(t, s.Run(context.Background()))
	return looked
}

// A lost reopening or opening is made good: at once for a live task, within a day for a finished one.
func TestSweep_RepairsLiveAndFinishedTasks(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusDone, taskmodel.StatusCancelled} {
		for _, openedOnly := range []bool{false, true} {
			w := newWorld(t, 7)
			w.actual("fix")
			w.task.Status = status
			if openedOnly {
				w.rec.PRs, w.rec.Opened = nil, []model.OpenedPR{{Repo: "acme/portal", Number: 7}}
			} else {
				w.rec.PRs[0].State = model.PRClosed
			}
			passes := 288
			if status == taskmodel.StatusReview {
				passes = 1
			}
			looked := 0
			for i := range passes {
				looked += w.pass(t, start.Add(time.Duration(i)*5*time.Minute))
			}
			assert.Equal(t, 1, looked, "a finished task is asked for once a day")
			assert.Equal(t, []string{"tier:fix"}, w.labels[7], "%s opened only %t", status, openedOnly)
			assert.Equal(t, 1, w.writes)
		}
	}
}

// fallbackSet sends an unconfirmed guess of contract to fix.
func fallbackSet() tasktier.Set {
	set := tasktier.Builtin()
	for i := range set {
		if set[i].Name == "contract" {
			set[i].Unmatched = "fix"
		}
	}
	return set
}

// The changes of a tier that send no trigger are picked up by the pass.
func TestSweep_AppliesChangesThatHaveNoHook(t *testing.T) {
	for name, step := range map[string]struct {
		change func(w *world)
		want   string
	}{
		"a pending diff":       {func(w *world) { w.task.Tier.Actual = tasktier.Actual{State: tasktier.StatePending} }, "tier:runtime"},
		"a corrected forecast": {func(w *world) { w.task.Tier.Actual, w.task.Tier.Predicted = tasktier.Actual{}, "infra" }, "tier:infra"},
		"an owner's choice":    {func(w *world) { w.task.Tier.Owner = "contract" }, "tier:contract"},
		"the repo is gone":     {func(w *world) { w.noRepo = true }, "tier:unknown"},
		"a changed set":        {func(w *world) { w.set = tasktier.Builtin() }, "tier:contract"},
	} {
		w := newWorld(t, 7)
		w.task.Tier.Predicted = "runtime"
		w.actual("fix")
		w.labels[7] = []string{"by alice", "tier:fix"}
		if name == "a changed set" { // an empty diff read under a set that sends the guess elsewhere
			w.set = fallbackSet()
			w.task.Tier.Predicted = "contract"
			w.task.Tier.Actual = tasktier.Actual{State: tasktier.StateComplete, Version: w.set.Version()}
			require.NoError(t, w.act.Sync(context.Background(), w.in))
			require.Equal(t, []string{"by alice", "tier:fix"}, w.labels[7])
		}
		step.change(w)
		w.pass(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		assert.Equal(t, []string{"by alice", step.want}, w.labels[7], name)
	}
}
