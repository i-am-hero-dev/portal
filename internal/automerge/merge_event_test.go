package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	taskmodel "iamhero.dev/internal/task/model"
)

func (w *world) events(t *testing.T) *service.Service {
	t.Helper()
	return webhooks(t, w.recs.store, "HERO", w.tasks.task)
}

func pullEvent(action string, merged bool) *delivery.PullRequest {
	pr := &delivery.PullRequest{
		Installation: 7, Action: action, Repo: "Alice/Portal", Number: 7, Title: "Do it", URL: "https://github.com/Alice/Portal/pull/7",
		State: "open", HeadBranch: "hero/HERO-9", HeadSHA: sha1, BaseBranch: "main", DefaultBranch: "main",
		MergeSHA: "7777777777777777777777777777777777777777", // GitHub's trial merge
	}
	if merged {
		pr.State, pr.Merged, pr.MergeSHA = "closed", true, squashSHA
	}
	return pr
}

// GitHub sends the "merged" event while it still answers the merge call. Both
// write the record of the task, and what either wrote is kept.
func TestActivity_MergedEventDuringTheMergeCallIsKept(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	events := w.events(t)
	ctx := context.Background()
	require.NoError(t, events.PullRequest(ctx, pullEvent("synchronize", false)))
	w.gh.repo.during = func() { require.NoError(t, events.PullRequest(ctx, pullEvent("closed", true))) }

	assert.Equal(t, ActionMerge, w.run(t).Action)

	rec := w.recs.rec
	require.Len(t, rec.PRs, 1, "one pull request, however its repo is spelled")
	assert.Equal(t, model.PRMerged, rec.PRs[0].State)
	assert.Equal(t, squashSHA, rec.PRs[0].MergeSHA)
	require.Len(t, rec.Commits, 1)
	assert.True(t, rec.Commits[0].OnDefault)
	assert.Equal(t, model.AutoMergeMerged, rec.FindAutoMerge("alice/portal", 7, sha1).Outcome, "and so is the verdict")
	assert.Equal(t, model.StageMerged, rec.Stage())
}

// The answer of GitHub is enough: the event may be lost, and one that was sent
// before the merge may come after it.
func TestActivity_MergeIsRecordedWithoutTheEvent(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	events := w.events(t)
	ctx := context.Background()
	require.NoError(t, events.PullRequest(ctx, pullEvent("opened", false)))
	assert.Empty(t, w.recs.rec.PRs[0].MergeSHA, "an open pull request has no merge")
	w.run(t)
	require.NoError(t, events.PullRequest(ctx, pullEvent("synchronize", false)))

	pr := w.recs.rec.PRs[0]
	assert.Equal(t, model.PRMerged, pr.State)
	assert.Equal(t, squashSHA, pr.MergeSHA)
	assert.Equal(t, sha1, pr.HeadSHA)
	assert.Equal(t, model.StageMerged, w.recs.rec.Stage())
}

// The merge went through, the answer did not: the next try finds the merged
// pull request and records the commit that GitHub names.
func TestActivity_LostAnswerStillRecordsTheMergeCommit(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Checks: 2})
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
	w.run(t)
	assert.Empty(t, w.gh.repo.merges)
	assert.True(t, w.recs.rec.LandedIn(map[string]bool{squashSHA: true}))
}
