package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

const saidMerged = "auto-merged PR #7 after 2 checks passed"

// toFinish is a world where our merge of the head went through three minutes ago and
// nobody finished it.
func toFinish(t *testing.T) (w *world, ctx context.Context, now *time.Time) {
	t.Helper()
	w, _, now = unanswered(t, sha1)
	w.act.GitHub = w.gh
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
	return w, tenant.Set(context.Background(), "u1"), now
}

func (w *world) outcome() string { return w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome }

// waits: a look finds that another one finishes the merge, and changes nothing.
func (w *world) waits(t *testing.T, ctx context.Context) { //nolint:revive // the test comes first
	t.Helper()
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, res)
	assert.Equal(t, model.AutoMergeMerging, w.outcome(), "nobody knows yet whether the task was told")
}

// finishes: the next look does what is left.
func (w *world) finishes(t *testing.T, ctx context.Context) { //nolint:revive // the test comes first
	t.Helper()
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, []string{saidMerged}, w.tasks.comments)
	assert.Equal(t, model.AutoMergeMerged, w.outcome())
}

// The comment of one look is on its way when another look comes to finish the merge, and
// then it fails: the other one did not take it for said.
func TestFinishMerged_AnotherWhileTheCommentFails(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.reserves("+a", "ra", "+a")
	w.tasks.failNext = 1
	w.tasks.saying = func() { w.waits(t, ctx) }
	_, err := w.act.judge(ctx, w.in)
	require.Error(t, err)
	assert.Nil(t, w.tasks.saying, "the other look came")
	assert.Empty(t, w.tasks.comments)
	w.finishes(t, ctx)
}

func TestFinishMerged_AnotherWhileTheCommentIsMade(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.tasks.saying = func() { w.waits(t, ctx) }
	w.finishes(t, ctx)
	_, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Len(t, w.tasks.comments, 1)
}

// A look died while it finished the merge: the next ones wait as long as a hold lasts.
func TestFinishMerged_AfterOneThatDied(t *testing.T) {
	w, ctx, now := toFinish(t)
	require.NoError(t, w.recs.rec.BeginFinish(&model.MergeFinish{Repo: "alice/portal", Number: 7, SHA: sha1, By: bson.NewObjectID(), Checks: 2}, &model.PR{}, *now))
	w.waits(t, ctx)
	*now = now.Add(2*time.Minute - time.Millisecond)
	w.waits(t, ctx)
	*now = now.Add(time.Millisecond)
	w.finishes(t, ctx)
}

// The time of the activity is over while it comments: the key is given back all the same.
func TestFinishMerged_TheContextEndsDuringTheComment(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.reserves("+a", "ra", "+a")
	short, end := context.WithCancel(ctx)
	w.tasks.failNext, w.tasks.saying = 1, end
	_, err := w.act.judge(short, w.in)
	require.Error(t, err)
	w.finishes(t, ctx)
}

func TestFinishMerged_TheLastWriteFails(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.reserves("+a", "-a")
	w.tasks.saying = func() { w.recs.failsNext() }
	_, err := w.act.judge(ctx, w.in)
	require.Error(t, err)
	assert.Equal(t, []string{saidMerged}, w.tasks.comments)
	assert.Equal(t, model.AutoMergeMerging, w.outcome())
	w.finishes(t, ctx)
}

// The merge is in the record and its comment failed. Then GitHub cannot be read any more:
// the report says what the record knows, and not that nobody knows.
func TestReportUnreadable_FinishesWhatTheRecordKnows(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.reserves("+a", "ra", "+a")
	w.tasks.failNext = 1
	_, err := w.act.judge(ctx, w.in)
	require.Error(t, err)
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
	for range 2 {
		require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		assert.Equal(t, []string{saidMerged}, w.tasks.comments)
		assert.Equal(t, model.AutoMergeMerged, w.outcome())
	}
	assert.Equal(t, squashSHA, w.recs.rec.FindPR("alice/portal", 7).MergeSHA, "the record keeps the commit")
}

// GitHub's event said that the pull request is merged, but nobody finished our merge of
// this head: the report does. A merge of another head is not ours to tell.
func TestReportUnreadable_AfterTheEventOfOurMerge(t *testing.T) {
	for head, says := range map[string][]string{sha1: {saidMerged}, sha2: nil} {
		w, ctx, _ := toFinish(t)
		w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
		w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, HeadSHA: head, MergeSHA: squashSHA})
		require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		assert.Equal(t, says, w.tasks.comments)
	}
}

// The look that finishes the merge does not know its commit. The one that sent the merge
// does, and has to wait: the commit is recorded all the same.
func TestFinishMerged_TheOneThatWaitsKnowsTheCommit(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.gh.repo.pr.MergeSHA = ""
	w.tasks.saying = func() {
		res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2)
		require.NoError(t, err)
		assert.Equal(t, mergeWait, res.Reason)
	}
	w.finishes(t, ctx)
	assert.Equal(t, squashSHA, w.recs.rec.FindPR("alice/portal", 7).MergeSHA)
}

// Two looks read our "merging" entry. Before they see the merge, another verdict takes its
// place, or it is dropped from a full list. Still only one of them finishes at a time.
func TestFinishMerged_AnotherVerdictReplacedTheEntry(t *testing.T) {
	for name, gone := range map[string]func(w *world){
		"replaced": func(w *world) {
			e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
			e.Outcome, e.Reason = model.AutoMergeNotMerged, "a check failed"
		},
		"dropped": func(w *world) { w.recs.rec.AutoMerges = nil },
	} {
		t.Run(name, func(t *testing.T) {
			w, ctx, _ := toFinish(t)
			w.reserves("+a", "ra", "+a")
			gone(w)
			finish := func() (Result, error) { return w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2) }
			w.tasks.failNext = 1
			w.tasks.saying = func() {
				res, err := finish()
				require.NoError(t, err)
				assert.Equal(t, mergeWait, res.Reason)
			}
			_, err := finish()
			require.Error(t, err)
			assert.Nil(t, w.tasks.saying, "the other look came")
			w.finishes(t, ctx)
		})
	}
}

// The entry is gone, and a look tells the task about another head. The one that has to
// wait stores the merge, or the next look would not know that it was ours.
func TestFinishMerged_WaitsAndKeepsTheMerge(t *testing.T) {
	w, ctx, now := toFinish(t)
	e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	e.SHA, e.Telling, e.At = sha2, bson.NewObjectID(), *now
	res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2)
	require.NoError(t, err)
	assert.Equal(t, mergeWait, res.Reason)
	*now = now.Add(2 * time.Minute)
	w.finishes(t, ctx)
}

func TestFinishMerged_TheHoldWasLost(t *testing.T) {
	w, ctx, now := toFinish(t)
	w.reserves("+a", "-a")
	w.tasks.saying = func() { w.recs.rec.FindFinish("alice/portal", 7, sha1).By = bson.NewObjectID() }
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, mergeWait, res.Reason)
	assert.Equal(t, model.AutoMergeMerging, w.outcome(), "the other look has the last word")
	*now = now.Add(2 * time.Minute)
	w.finishes(t, ctx)
}

// The entry is gone when the comment is made. Nobody else would write "merged" then.
func TestFinishMerged_TheEntryIsGoneAfterTheComment(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.tasks.saying = func() { w.recs.rec.AutoMerges = nil }
	w.finishes(t, ctx)
}

// Our merge of a head got no answer. Then a newer head was pushed and merged by somebody.
func TestJudge_AMergeOfAnotherHeadIsNotOurs(t *testing.T) {
	w, ctx, _ := toFinish(t)
	w.gh.repo.pr.HeadSHA = sha2
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.NotEqual(t, ActionMerge, res.Action)
	assert.Empty(t, w.tasks.comments)
	pr := w.recs.rec.FindPR("alice/portal", 7)
	assert.True(t, pr == nil || pr.MergeSHA == "", "the commit belongs to the other head")
}
