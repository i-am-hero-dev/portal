package automerge

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestActivity_PendingChecksSayNothing(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.repo.checks = append(okChecks(), Check{Name: "e2e", Status: "in_progress"})
	res := w.run(t)
	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, w.recs.rec.AutoMerges)
	assert.Empty(t, w.gh.repo.merges)
}

func TestActivity_GitHubRefusesTheMerge(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.repo.mergeErr = fmt.Errorf("%w (head branch was modified)", ErrMergeRefused)
	assert.Equal(t, Result{Action: ActionWait, Reason: refusedWait}, w.run(t))
	assert.Empty(t, w.tasks.comments, "it is judged again first")
	w.in.LastMerge = true
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "head branch was modified")
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
}

func TestActivity_AppWithoutAccessIsAVerdictNotARetry(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.openErr = ErrNoAccess
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Contains(t, w.tasks.comments[0], "cannot merge in this repo")
}

func TestActivity_FinishesAMergeWhoseRecordingWasLost(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	// The merge call went through, the activity died before it recorded it.
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Checks: 2})
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open = true, false
	w.run(t)
	assert.Empty(t, w.gh.repo.merges, "no second merge")
	assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
}

// An input with no tenant is refused before any storage is touched: storage
// that needs a tenant panics without one, and a panic would crash the worker.
// Dropping the check and filtering without a tenant instead would read across
// tenants, so the activity stops here.
func TestActivity_NoTenantIsRefusedBeforeStorage(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	in := w.in
	in.TenantID = ""
	require.NotPanics(t, func() {
		_, err := w.act.Run(context.Background(), in)
		require.Error(t, err)
		var app *temporal.ApplicationError
		require.ErrorAs(t, err, &app)
		assert.True(t, app.NonRetryable())
	})
	assert.Zero(t, w.gh.opened)
}

func TestActivity_BadInputIsNotRetried(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	for _, in := range []Input{
		{}, {TenantID: "u1", TaskID: "x", Repo: "a/b", PR: 1, SHA: sha1},
		{TenantID: "u1", TaskID: w.in.TaskID, Repo: "a/b/c", PR: 1, SHA: sha1},
		{TenantID: "u1", TaskID: w.in.TaskID, Repo: "a/b", PR: 0, SHA: sha1},
		{TenantID: "u1", TaskID: w.in.TaskID, Repo: "a/b", PR: 1, SHA: "abc"},
	} {
		_, err := w.act.Run(context.Background(), in)
		require.Error(t, err)
	}
	assert.Zero(t, w.gh.opened)
}
