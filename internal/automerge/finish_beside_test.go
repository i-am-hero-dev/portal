package automerge

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

func entryOf(outcome string, w *world) *model.AutoMerge {
	return &model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: outcome, At: w.act.now(), Attempt: bson.NewObjectID()}
}

// A look judged the pull request before it was merged and starts an attempt of its own,
// which it takes back while the task is told about the merge. The hold of the look that
// tells it stays, whatever lies under that attempt.
func TestFinishMerged_AnAttemptIsTakenBack(t *testing.T) {
	for name, under := range map[string]string{"nothing is under it": "", "a verdict is under it": model.AutoMergeNotMerged} {
		t.Run(name, func(t *testing.T) {
			w, ctx, _ := toFinish(t)
			w.reserves("+a", "ra", "+a")
			w.recs.rec.AutoMerges = nil
			if under != "" {
				w.recs.rec.AutoMerges = []model.AutoMerge{*entryOf(under, w)}
			}
			attempt := entryOf(model.AutoMergeMerging, w)
			require.NoError(t, w.recs.rec.StartMerging(attempt))
			w.tasks.failNext = 1
			w.tasks.saying = func() {
				require.NoError(t, w.recs.rec.StopMerging(attempt))
				res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2)
				require.NoError(t, err)
				assert.Equal(t, mergeWait, res.Reason)
			}
			_, err := w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2)
			require.Error(t, err)
			assert.Nil(t, w.tasks.saying, "the other look came")
			assert.Error(t, w.recs.rec.StartMerging(entryOf(model.AutoMergeMerging, w)), "it is merged")
			w.finishes(t, ctx)
		})
	}
}

// Another look tells the task why this head, or an older one, is not merged, and may move the task back: the
// merge is told after that, and the hold of that look stays.
func TestFinishMerged_WhileAVerdictIsTold(t *testing.T) {
	for _, head := range []string{sha1, sha2} {
		w, ctx, _ := toFinish(t)
		telling := entryOf(model.AutoMergeCheckFailed, w)
		telling.Telling, telling.SHA = bson.NewObjectID(), head
		require.NoError(t, w.recs.rec.Settle(telling))
		res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, squashSHA, 2)
		require.NoError(t, err)
		assert.Equal(t, mergeWait, res.Reason)
		assert.Empty(t, w.tasks.comments)
		assert.Error(t, w.recs.rec.HoldUnanswered("alice/portal", 7, bson.NewObjectID(), w.act.now()), "it is known that it is merged")
		require.NoError(t, w.recs.rec.Told(telling), "its hold is still there")
		w.finishes(t, ctx)
	}
}

// The comment failed, and the entry of the head says something else. Whoever looks
// next finishes the merge: a look that reads GitHub, one that has no access, or the report.
func TestFinishMerged_AVerdictAfterTheCommentFailed(t *testing.T) {
	for _, next := range []string{"look", "no access", "report"} {
		t.Run(next, func(t *testing.T) {
			w, ctx, _ := toFinish(t)
			w.reserves("+a", "ra", "+a")
			w.tasks.failNext = 1
			_, err := w.act.judge(ctx, w.in)
			require.Error(t, err)
			assert.Error(t, w.recs.rec.Settle(entryOf(model.AutoMergeNotMerged, w)), "a look with an old record")
			w.recs.rec.SetAutoMerge(entryOf(model.AutoMergeNotMerged, w))
			switch next {
			case "look":
				w.finishes(t, ctx)
			case "no access":
				w.act.GitHub = &routedGitHub{}
				w.finishes(t, ctx)
			case "report":
				w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
				require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
				assert.Equal(t, []string{saidMerged}, w.tasks.comments)
				assert.Equal(t, model.AutoMergeMerged, w.outcome())
			}
			assert.Empty(t, w.recs.rec.Finishes)
			assert.Equal(t, squashSHA, w.recs.rec.FindPR("alice/portal", 7).MergeSHA)
		})
	}
}

// The looks that know the commit of the merge have to wait for a verdict that is being
// told. Then nobody can read GitHub any more: the merge is finished with that commit.
func TestFinishMerged_TheCommitOutlivesTheWait(t *testing.T) {
	for _, next := range []string{"no access", "report"} {
		for _, first := range []string{squashSHA, ""} {
			w, ctx, _ := toFinish(t)
			telling := entryOf(model.AutoMergeCheckFailed, w)
			telling.Telling = bson.NewObjectID()
			require.NoError(t, w.recs.rec.Settle(telling))
			for _, merged := range []string{first, squashSHA} {
				res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, merged, 2)
				require.NoError(t, err)
				require.Equal(t, mergeWait, res.Reason)
			}
			require.NoError(t, w.recs.rec.Told(telling))
			if next == "report" {
				w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
				require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
			} else {
				w.act.GitHub = &routedGitHub{}
				w.finishes(t, ctx)
			}
			assert.Equal(t, []string{saidMerged}, w.tasks.comments)
			hasMergeCommit(t, w)
		}
	}
}

// The merge was finished without its commit. A look that knows it adds it.
func TestFinishMerged_TheCommitComesLast(t *testing.T) {
	w, ctx, _ := toFinish(t)
	res, err := w.act.finishMerged(ctx, w.in, w.tasks.task, "", 2)
	require.NoError(t, err)
	assert.Equal(t, ActionMerge, res.Action)
	require.Empty(t, w.recs.rec.FindPR("alice/portal", 7).MergeSHA)
	w.finishes(t, ctx) // a new look, with the record as it is now
	assert.Equal(t, []string{saidMerged}, w.tasks.comments)
	hasMergeCommit(t, w)
}

// The report reads our merge while an attempt may still go on, so it waits. Then nobody can
// read GitHub any more: the merge is finished with the commit that the report read.
func TestReportUnreadable_KeepsTheCommitWhileItWaits(t *testing.T) {
	for _, next := range []string{"no access", "report"} {
		for _, live := range []string{sha1, sha2} {
			for _, known := range []bool{true, false} { // a look stored the merge before, without its commit
				t.Run(next+" "+live[:1], func(t *testing.T) {
					w, ctx, now := toFinish(t)
					if known {
						w.recs.rec.MergeSeen(&model.MergeFinish{Repo: "alice/portal", Number: 7, SHA: sha1, Checks: 2})
					}
					attempt := entryOf(model.AutoMergeMerging, w)
					attempt.SHA, attempt.Checks = live, 2
					w.recs.rec.SetAutoMerge(attempt)
					require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")))
					assert.Empty(t, w.tasks.comments)
					require.True(t, w.recs.rec.FindAutoMerge("alice/portal", 7, live).Merging(*now), "the attempt stays")

					*now = now.Add(3 * time.Minute)
					if next == "report" {
						w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
						require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
					} else {
						w.act.GitHub = &routedGitHub{}
						w.finishes(t, ctx)
					}
					assert.Equal(t, []string{saidMerged}, w.tasks.comments)
					hasMergeCommit(t, w)
				})
			}
		}
	}
}

// The merge was finished without its commit. A report that reads it adds it.
func TestReportUnreadable_AddsTheCommitAfterTheEnd(t *testing.T) {
	w, ctx, _ := toFinish(t)
	_, err := w.act.finishMerged(ctx, w.in, w.tasks.task, "", 2)
	require.NoError(t, err)
	require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
	assert.Equal(t, []string{saidMerged}, w.tasks.comments)
	hasMergeCommit(t, w)
}

// The merge is sent after the record was read and before GitHub is read. Its answer is lost.
func TestFinishMerged_SentAfterTheRecordWasRead(t *testing.T) {
	for _, report := range []bool{false, true} {
		w, ctx, now := toFinish(t)
		w.recs.rec.AutoMerges = nil
		w.gh.repo.reading = func() {
			attempt := entryOf(model.AutoMergeMerging, w)
			attempt.At, attempt.Checks = now.Add(-3*time.Minute), 2
			w.recs.rec.SetAutoMerge(attempt)
		}
		if report {
			require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
		} else {
			w.finishes(t, ctx)
		}
		assert.Equal(t, []string{saidMerged}, w.tasks.comments)
		hasMergeCommit(t, w)
	}
}

// A second attempt finds, right before its call, that the first one merged the head. The
// answer of the first is lost and GitHub cannot be read any more.
func TestPRMoved_KeepsTheCommitOfAnotherAttempt(t *testing.T) {
	w, ctx, _ := toFinish(t)
	second := entryOf(model.AutoMergeMerging, w)
	require.NoError(t, w.recs.rec.StartMerging(second))
	judged := okPR()
	moved, err := w.act.prMoved(ctx, w.gh.repo, w.tasks.task, second, &judged)
	require.NoError(t, err)
	require.True(t, moved)
	w.act.GitHub = &routedGitHub{}
	w.finishes(t, ctx)
	hasMergeCommit(t, w)
}

func hasMergeCommit(t *testing.T, w *world) {
	t.Helper()
	assert.Equal(t, squashSHA, w.recs.rec.FindPR("alice/portal", 7).MergeSHA)
	assert.True(t, slices.ContainsFunc(w.recs.rec.Commits, func(c model.Commit) bool { return c.SHA == squashSHA }), "a deploy is matched by it")
}
