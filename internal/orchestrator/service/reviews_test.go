package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// The run it started stays below the limit; the review of that work crosses it.
func TestOrchestrator_ReviewsReachTheLimit(t *testing.T) {
	w := newWorld(t)
	w.on() // 5 USD
	w.spends(4, 0)
	require.NoError(t, w.may(model.RoleExecutor))

	w.spends(4, 2)
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrLimit)
	w.set.ToldDay = model.NoticeDay(w.now()) // as stored after the first one
	require.ErrorIs(t, w.may(model.RoleExecutor), orchestrator.ErrLimit)
	assert.Equal(t, []float64{6}, w.told(), "the owner is told once")
	st := w.state()
	assert.Equal(t, orchestrator.StatusLimit, st.Status)
	assert.InDelta(t, 6, st.Today.USD, 1e-9)
	assert.Zero(t, st.Today.UnpricedRuns)
}

// A live hosted review of a commit is counted as one, and takes no place of an executor.
func TestOrchestrator_HostedCommitReviews(t *testing.T) {
	w := newWorld(t)
	w.on()
	commit := func(live bool) *runnermodel.Run {
		return &runnermodel.Run{Live: live, ReviewTasks: []string{"DEMO-9"}, CommitReview: &runnermodel.CommitReview{SHA: "1a2b3c4d"}}
	}
	w.hosted = []*runnermodel.Run{commit(true), commit(false), {Live: true}}
	st := w.state()
	assert.Equal(t, 1, st.Reviewing)
	assert.Zero(t, st.Executors)
}
