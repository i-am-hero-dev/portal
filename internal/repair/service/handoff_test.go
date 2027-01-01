package service_test

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The guarded hand-over reads the task and the pull request anew when the run ends.
func TestHandoff_Guard(t *testing.T) {
	// Each case gives what the guard calls, and the head to judge.
	now := func(n repair.Now) func(*rig, *model.Lane) (string, []*mock.Call) {
		return func(r *rig, _ *model.Lane) (string, []*mock.Call) {
			return "", []*mock.Call{r.read(r.review()), r.current(n)}
		}
	}
	for name, guard := range map[string]func(*rig, *model.Lane) (string, []*mock.Call){
		"still in conflict and approved": func(r *rig, l *model.Lane) (string, []*mock.Call) {
			return "", []*mock.Call{r.read(r.review()), r.current(at("h1")), r.sendBack(l, 1, "h1", nil, nil)}
		},
		"pushed": func(r *rig, _ *model.Lane) (string, []*mock.Call) {
			return "h2", []*mock.Call{r.read(r.review()), r.current(at("h2"))}
		},
		"approval lost":     now(repair.Now{Head: "h1", Conflict: true}),
		"conflict resolved": now(repair.Now{Head: "h1", Approved: true}),
		"held": func(r *rig, _ *model.Lane) (string, []*mock.Call) {
			return "", []*mock.Call{r.read(r.held())}
		},
		"moved out of review": func(r *rig, _ *model.Lane) (string, []*mock.Call) {
			moved := r.review()
			moved.Status = taskmodel.StatusInProgress
			return "", []*mock.Call{r.read(moved)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			l := r.lane(model.Made)
			r.ended(l)
			look, calls := guard(r, l)
			finish := r.handOver(l, 1, look, calls...)
			if look != "" {
				r.judged(finish, l, look, nil)
			}
			require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
		})
	}
}

// A session claimed after the run ended, before the hand-over: nothing is sent back.
func TestHandoff_ClaimedMeanwhile(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.read(r.claimed()) // deleted?
	r.runRead(r.stored(l, runmodel.RunCleaned))
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.silent(l, 1, r.claimed())
	r.sweep(l)
}
