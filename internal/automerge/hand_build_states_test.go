package automerge

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

func TestBuild_ALookBeforeTheLabelSaysNothing(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.labelDown = ErrLabelRefused
	w.gh.repo.unlabelling = func() { w.run(t) } // a second look, between the take and the label

	w.run(t)

	assert.Equal(t, model.BuildRefused, w.built().State)
	assert.Empty(t, w.tasks.comments, "no label was put on")
}

func TestBuild_TheStatesFollowTheRun(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)
	assert.Equal(t, model.BuildRequested, w.built().State)

	w.newRun(2, "in_progress", "", "")
	assert.Equal(t, buildRunsWait, w.run(t).Reason)
	assert.Equal(t, model.BuildRunning, w.built().State)

	w.newRun(2, "completed", "success", "")
	w.run(t)
	assert.Equal(t, model.BuildEnded, w.built().State)
	assert.Equal(t, "success", w.built().Result)
}

// onlyRun lists this run alone, as GitHub may: no check and no run of the red one.
func (w *world) onlyRun(id int64, status, conclusion string) {
	w.gh.repo.checks = w.gh.repo.checks[:1:1]
	w.addCheck(id, "build", status, conclusion, "")
}

// runLines are the lines of the history that name a new run.
func (w *world) runLines() (out []string) {
	for _, c := range w.tasks.comments {
		if strings.Contains(c, "lists the new run") {
			out = append(out, c)
		}
	}
	return out
}

func TestBuild_LatestChecksOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		status, conclusion, state string
		action                    Action
	}{
		"only the green one":   {"completed", "success", model.BuildEnded, ActionMerge},
		"only the running one": {"in_progress", "", model.BuildRunning, ActionWait},
	} {
		w := redBuild(t)
		w.askBuild(t)
		w.run(t)
		w.onlyRun(2, tc.status, tc.conclusion)

		res := w.run(t)

		assert.Equal(t, tc.action, res.Action, name)
		assert.Equal(t, tc.state, w.built().State, name)
		require.Len(t, w.runLines(), 1, name)
		assert.Contains(t, w.runLines()[0], "https://github.com/alice/portal/actions/runs/2", name)
		assert.Contains(t, w.tasks.comments[0], "the owner asked", name)
	}
}
