package automerge

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "head branch was modified")
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.FindAutoMerge("tggo/iamhero.dev", 7, sha1).Outcome)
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
	w.recs.rec.SetAutoMerge(model.AutoMerge{Repo: "tggo/iamhero.dev", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Checks: 2})
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open = true, false
	w.run(t)
	assert.Empty(t, w.gh.repo.merges, "no second merge")
	assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("tggo/iamhero.dev", 7, sha1).Outcome)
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
