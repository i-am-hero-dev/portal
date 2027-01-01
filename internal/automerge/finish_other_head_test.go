package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// otherHead is a world where our merge of sha1 waits to be finished, no look does it, and
// the next one is at sha2. The record names the commit, and GitHub's event did not come.
func otherHead(t *testing.T) (w *world, ctx context.Context, now *time.Time) {
	t.Helper()
	w, ctx, now = toFinish(t)
	w.recs.rec.AutoMerges = nil
	w.storeFinish()
	w.in.SHA = sha2
	return w, ctx, now
}

func (w *world) storeFinish() {
	w.recs.rec.MergeSeen(&model.MergeFinish{Repo: "alice/portal", Number: 7, SHA: sha1, Checks: 2, MergeSHA: squashSHA})
}

func (w *world) github(how string) {
	switch how {
	case "unreadable":
		w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
	case "no access":
		w.act.GitHub = &routedGitHub{}
	case "still open":
		w.gh.repo.pr.Merged, w.gh.repo.pr.Open = false, true
	case "open at another head":
		w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.HeadSHA = false, true, sha2
	case "closed":
		w.gh.repo.pr.Merged = false
	}
}

// told: the task heard of the merge of sha1 once, and of nothing else.
func (w *world) told(t *testing.T) {
	t.Helper()
	assert.Equal(t, []string{saidMerged}, w.tasks.comments)
	require.NotNil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1))
	assert.Equal(t, model.AutoMergeMerged, w.outcome())
	assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha2))
	assert.Empty(t, w.recs.rec.Finishes)
	pr := w.recs.rec.FindPR("alice/portal", 7)
	require.NotNil(t, pr)
	assert.Equal(t, []string{model.PRMerged, sha1, squashSHA}, []string{pr.State, pr.HeadSHA, pr.MergeSHA})
}

func TestReportUnreadable_FinishesTheMergeOfAnotherHead(t *testing.T) {
	for _, github := range []string{"unreadable", "readable", "still open", "open at another head", "closed"} {
		for name, event := range map[string]bool{"no event": false, "the event came": true} {
			t.Run(github+", "+name, func(t *testing.T) {
				w, ctx, _ := otherHead(t)
				w.github(github)
				if event {
					w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, HeadSHA: sha1, MergeSHA: squashSHA})
				}
				for range 2 {
					require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
					w.told(t)
				}
			})
		}
	}
}

func TestJudge_FinishesTheMergeOfAnotherHead(t *testing.T) {
	for _, github := range []string{"readable", "no access", "still open", "open at another head", "closed", "switched off"} {
		t.Run(github, func(t *testing.T) {
			w, ctx, _ := otherHead(t)
			w.github(github)
			if github == "switched off" {
				w.act.Settings = fakeSettings{on: false}
			}
			res, err := w.act.judge(ctx, w.in)
			require.NoError(t, err)
			assert.Equal(t, ActionMerge, res.Action)
			w.told(t)
		})
	}
}

// The look that finishes the merge may still be at it, or it died: another head waits
// as long as its hold lasts.
func TestAnotherHead_WaitsForTheLookThatFinishes(t *testing.T) {
	w, ctx, now := otherHead(t)
	require.NoError(t, w.recs.rec.BeginFinish(&model.MergeFinish{Repo: "alice/portal", Number: 7, SHA: sha1, By: bson.NewObjectID()}, &model.PR{}, *now))
	*now = now.Add(2*time.Minute - time.Millisecond)
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, res)
	w.github("unreadable")
	require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")))
	assert.Empty(t, w.tasks.comments)
	*now = now.Add(time.Millisecond)
	require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
	w.told(t)
}

func TestJudge_TheMergeOfAnotherHeadIsStoredMeanwhile(t *testing.T) {
	w, ctx, _ := otherHead(t)
	w.recs.rec.Finishes = nil
	w.gh.repo.reading = w.storeFinish
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, ActionMerge, res.Action)
	w.told(t)
}

// Also while the task is told another verdict on the head of the report: that one is no
// reason to say nothing about the merge.
func TestReportUnreadable_TheMergeOfAnotherHeadIsStoredMeanwhile(t *testing.T) {
	for name, verdict := range map[string]bool{"no verdict": false, "another verdict is told": true} {
		t.Run(name, func(t *testing.T) {
			w, ctx, _ := otherHead(t)
			w.recs.rec.Finishes = nil
			w.github("unreadable")
			e := entryOf(model.AutoMergeCheckFailed, w)
			e.SHA, e.Telling = sha2, bson.NewObjectID()
			if verdict {
				require.NoError(t, w.recs.rec.Settle(e))
			}
			w.afterFind(1, func() {
				w.storeFinish()
				w.recs.changed()
			})
			require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")))
			assert.Empty(t, w.tasks.comments)
			require.Equal(t, verdict, w.recs.rec.Told(e) == nil)
			require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
			assert.Equal(t, []string{saidMerged}, w.tasks.comments)
			assert.Empty(t, w.recs.rec.Finishes)
		})
	}
}

// The look decided from what it had read, and the merge is stored before it settles.
func TestSettle_TheMergeOfAnotherHeadIsStoredMeanwhile(t *testing.T) {
	for _, action := range []Action{ActionIgnore, ActionWait, ActionBlock, ActionFail} {
		w, ctx, _ := otherHead(t)
		res, err := w.act.settle(ctx, w.in, w.tasks.task, Decision{Action: action, Reason: "x"})
		require.NoError(t, err)
		assert.Equal(t, ActionMerge, res.Action)
		w.told(t)
	}
}

func TestReportUnreadable_WaitsForAnAttemptAtTheMergedHead(t *testing.T) {
	w, ctx, now := otherHead(t)
	w.github("closed")
	w.recs.rec.AutoMerges = []model.AutoMerge{*entryOf(model.AutoMergeMerging, w)}
	require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")))
	assert.Empty(t, w.tasks.comments)
	*now = now.Add(2 * time.Minute)
	require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
	w.told(t)
}

// cleansUp is otherHead with a merge call of sha1 that is over, and the merge is stored to
// be finished right after the record was read: taking the call away reads it once more.
func cleansUp(t *testing.T, github string) (*world, context.Context) {
	t.Helper()
	w, ctx, now := otherHead(t)
	call := entryOf(model.AutoMergeMerging, w)
	call.At = now.Add(-3 * time.Minute)
	w.recs.rec.AutoMerges, w.recs.rec.Finishes = []model.AutoMerge{*call}, nil
	w.github(github)
	w.afterFind(1, func() {
		w.storeFinish()
		w.recs.changed()
	})
	return w, ctx
}

func TestReportUnreadable_TheMergeIsStoredBeforeTheCleanUp(t *testing.T) {
	for _, github := range []string{"still open", "open at another head", "closed"} {
		t.Run(github, func(t *testing.T) {
			w, ctx := cleansUp(t, github)
			require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
			w.told(t)
		})
	}
}

func TestJudge_TheMergeIsStoredBeforeTheCleanUp(t *testing.T) {
	for _, github := range []string{"still open", "open at another head", "closed"} {
		t.Run(github, func(t *testing.T) {
			w, ctx := cleansUp(t, github)
			res, err := w.act.judge(ctx, w.in)
			require.NoError(t, err)
			assert.Equal(t, ActionMerge, res.Action)
			w.told(t)
		})
	}
}
