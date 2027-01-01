package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge/mocks/stores"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// world is one agent PR ready to merge, and the activity over it.
type world struct {
	act   *Activity
	gh    *fakeGitHub
	tasks *fakeTasks
	recs  *records
	in    Input
	keys  *stores.Said
	*askedKeys
}

func newWorld(t *testing.T, status string) *world {
	t.Helper()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9", Title: "Do it", ProjectID: bson.NewObjectID(), Status: status}
	gh := &fakeGitHub{repo: &fakeRepo{pr: okPR(), checks: okChecks()}}
	recs := newRecords(t, deliverymocks.NewStorage(t), &model.Delivery{
		TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID,
		Branches: []model.Branch{{Repo: "alice/portal", Name: "hero/HERO-9", LastSHA: sha1}},
	})
	noOtherRecords(recs.store)
	keys, asked := newKeys(t)
	w := &world{gh: gh, tasks: &fakeTasks{task: task}, recs: recs, keys: keys, askedKeys: asked}
	w.act = &Activity{
		GitHub: gh, Tasks: w.tasks, Settings: fakeSettings{on: true}, Records: recs.store, Said: w.keys, Log: zap.NewNop(),
		Reviews: &fakeReviews{}, // the head has its ok
		Runs:    fakeRuns{prs: []RunPR{{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"}}},
	}
	w.in = Input{TenantID: "u1", TaskID: task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1}
	return w
}

func (w *world) run(t *testing.T) Result {
	t.Helper()
	res, err := w.act.Run(context.Background(), w.in)
	require.NoError(t, err)
	return res
}

func TestActivity_MergesOnceAndIsIdempotentOnRedelivery(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	res := w.run(t)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges, "merged the judged head")
	assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
	assert.Equal(t, []string{taskmodel.StatusReview}, w.tasks.moves, "to review, never done")
	e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	require.NotNil(t, e)
	assert.Equal(t, model.AutoMergeMerged, e.Outcome)

	// The webhook is redelivered, and a retried activity runs again: the PR is
	// already merged, so nothing is called and nothing is said twice.
	w.run(t)
	w.gh.repo.pr = okPR() // even if GitHub still showed it open, our record stops a second merge
	w.run(t)
	assert.Len(t, w.gh.repo.merges, 1)
	assert.Len(t, w.tasks.comments, 1)
}

func TestActivity_SettingOffTouchesNothing(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.act.Settings = fakeSettings{on: false}
	res := w.run(t)
	assert.Equal(t, ActionIgnore, res.Action)
	assert.Zero(t, w.gh.opened, "no token minted for a project that did not opt in")
	assert.Empty(t, w.tasks.comments)
}

func TestActivity_PRNotFromARunIsNeverMerged(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.act.Runs = fakeRuns{}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Zero(t, w.gh.opened)
	assert.Equal(t, []string{"PR #7 not merged: PR #7 was opened neither by iamhero for this task (open_pr) nor by a run of it"}, w.tasks.comments)
}

func TestActivity_FailedCheckMovesReviewBackOnceAndNamesTheCheck(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.reserves("+a", "-a")
	w.gh.repo.checks = append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "failure"})
	res := w.run(t)
	assert.Equal(t, ActionFail, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "check e2e failure")

	w.run(t) // another check run of the same head reaches the same verdict
	assert.Len(t, w.tasks.comments, 1, "once per sha")
	assert.Len(t, w.tasks.moves, 1)
}

func TestActivity_FailedCheckLeavesATaskNotInReviewWhereItIs(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.repo.checks = []Check{{Name: "e2e", Status: "completed", Conclusion: "failure"}}
	w.run(t)
	assert.Empty(t, w.tasks.moves)
	assert.Len(t, w.tasks.comments, 1)
}

func TestActivity_NotMergedIsSaidOncePerShaAndReason(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.reserves("+a", "-a")
	w.gh.repo.pr.MergeableState = "dirty"
	w.run(t)
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "not merged: the PR conflicts with main")

	w.gh.repo.pr.MergeableState = "blocked" // another reason for the same sha
	w.run(t)
	assert.Len(t, w.tasks.comments, 2)

	// After the owner fixes it, a later check run of the same head merges.
	w.gh.repo.pr.MergeableState = "clean"
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
}
