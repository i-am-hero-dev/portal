package reaction

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func TestAnOKIsSaidAndWakesTheMerge(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.prs = []deliverymodel.PR{
		{Repo: "Acme/Shop", Number: 7, State: deliverymodel.PROpen, HeadSHA: shaA}, {Repo: "acme/shop", Number: 8, State: deliverymodel.PROpen, HeadSHA: shaB},
	}
	d.play(t, map[time.Duration]func(){5 * time.Minute: func() { d.settle(taskmodel.ReviewOK) }})
	assert.Equal(t, []string{"claude-sonnet-5-6"}, d.started)
	assert.Empty(t, d.reviews, "its session posted the verdict itself")
	require.Len(t, d.again, 1, "only the PR whose head was reviewed")
	assert.Equal(t, 7, d.again[0].PR)
	assert.Empty(t, d.moves)
	assert.Empty(t, d.stopped)
}

func TestABackMovesTheTaskOnlyWhenItHolds(t *testing.T) {
	back := func(d *desk) map[time.Duration]func() {
		return map[time.Duration]func(){time.Minute: func() { d.settle(taskmodel.ReviewBack) }}
	}
	d := newDesk(tasktier.HoldsMerge)
	d.prs = []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen, HeadSHA: shaA}}
	d.play(t, back(d))
	assert.Equal(t, []string{taskmodel.StatusInProgress}, d.moves)
	assert.Len(t, d.again, 1, "auto-merge says why the PR waits")

	advisory := newDesk(tasktier.HoldsNone)
	advisory.r.Review = tasktier.ReviewSecurity
	advisory.play(t, back(advisory))
	assert.Len(t, advisory.reviews, 1, "the runner posts it, so the comment is still to be written")
	assert.Empty(t, advisory.moves)

	closed := newDesk(tasktier.HoldsBoth)
	closed.status = taskmodel.StatusDone
	closed.play(t, back(closed))
	assert.Empty(t, closed.moves, "a person closed it meanwhile")
}

func TestAHangingReviewerIsReplacedOnce(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	took := d.play(t, nil)
	assert.Equal(t, []string{"claude-sonnet-5-6", "claude-fable-5-2"}, d.started)
	assert.Len(t, d.stopped, 2)
	assert.Equal(t, StateExpired, d.r.State)
	assert.InDelta(t, 60, took.Minutes(), 3)
	require.Len(t, d.comments, 1)
	assert.Contains(t, d.comments[0], "No reviewer for "+shaA[:8])
	assert.Contains(t, d.comments[0], "waits for an ok of another review on "+shaA[:8])
	assert.True(t, d.r.HoldsMerge(), "it holds until another review says ok")
}

// A run that cannot be started at all must not leave the task waiting in silence.
func TestNoRunCanBeStarted(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.noStart = errors.New("the database is away")
	d.play(t, nil)
	assert.Equal(t, StateFailed, d.r.State)
	require.Len(t, d.comments, 1)
	assert.Contains(t, d.comments[0], "could not be started")
	assert.Len(t, d.told, 1)
}

func TestADeadRunIsReplacedAtOnce(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	took := d.play(t, map[time.Duration]func(){
		2 * time.Minute: func() { d.ended[d.r.Attempts[0].RunID] = "the sandbox did not start" },
		9 * time.Minute: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, StateOK, d.r.State)
	assert.Equal(t, "the sandbox did not start", d.r.Attempts[0].Problem)
	assert.Less(t, took, 15*time.Minute)
	assert.Empty(t, d.comments)
}

func TestAnUnknownAuthorGetsNoReview(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.unknown = true
	took := d.play(t, nil)
	assert.Empty(t, d.started)
	assert.Equal(t, StateFailed, d.r.State)
	assert.InDelta(t, AuthorTime.Minutes(), took.Minutes(), 2)
	require.Len(t, d.comments, 1)
	assert.Contains(t, d.comments[0], "not known which model")

	late := newDesk(tasktier.HoldsBoth)
	late.unknown = true
	late.play(t, map[time.Duration]func(){
		4 * time.Minute: func() { late.unknown = false }, // the session's usage came
		9 * time.Minute: func() { late.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, StateOK, late.r.State)
}

func TestANewerCommitStopsTheReview(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.play(t, map[time.Duration]func(){3 * time.Minute: func() { d.r.Stale = true }})
	assert.Len(t, d.stopped, 1)
	assert.Len(t, d.started, 1)
	assert.Empty(t, d.comments)
	assert.Empty(t, d.moves)
}
