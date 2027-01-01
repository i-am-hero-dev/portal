package automerge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// unanswered is a world where the merge of a head got no answer three minutes ago and
// GitHub does not give the pull request.
func unanswered(t *testing.T, sha string) (*world, *fakeTiers, *time.Time) {
	t.Helper()
	w, ft := tierWorld(t, "a.go")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return now }
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha, Outcome: model.AutoMergeMerging, Checks: 2, At: now.Add(-3 * time.Minute), Attempt: bson.NewObjectID()})
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
	return w, ft, &now
}

// Two reports read the same attempt, and GitHub tells both that it merged: one of them
// ends completely while the other one waits for GitHub.
func TestReportUnreadable_TwoFinishOneMerge(t *testing.T) {
	w, _, now := unanswered(t, sha1)
	began := *now
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
	first := true
	w.act.GitHub = openHook{w.gh, func() {
		if first {
			first = false
			require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
			*now = began.Add(time.Second)
		}
	}}
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	assert.False(t, first)
	assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
	assert.LessOrEqual(t, len(w.tasks.moves), 1)
	entry := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	assert.Equal(t, model.AutoMergeMerged, entry.Outcome)
	assert.Equal(t, began, entry.At, "the slower one changes nothing")
}

// openHook does something before GitHub answers.
type openHook struct {
	GitHub
	before func()
}

func (g openHook) Open(ctx context.Context, tenantID string, project bson.ObjectID, repo string) (Repo, error) {
	g.before()
	return g.GitHub.Open(ctx, tenantID, project, repo)
}

// While the task is told that nobody knows whether the pull request is merged, another
// look can read it again. It neither merges nor says that it is merged before that.
func TestReportUnreadable_HoldsThePullRequestWhileItTells(t *testing.T) {
	for name, sent := range map[string]string{
		"the attempt was at the head before": sha2, "the attempt was at this head": sha1,
		"the attempt was at the head before, below a verdict": sha2, "the attempt was at this head, below a verdict": sha1,
	} {
		for _, github := range []string{"open", "merged", "merged, no commit yet"} {
			merged := github != "open"
			for _, during := range []string{"the tier", "the comment"} {
				t.Run(name+", on GitHub it is "+github+", during "+during, func(t *testing.T) {
					w, ft, _ := unanswered(t, sent)
					if strings.HasSuffix(name, "below a verdict") {
						require.NoError(t, w.recs.rec.Settle(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sent, Outcome: model.AutoMergeNotMerged, Reason: "no access", At: w.act.now()}))
					}
					attempt := *w.recs.rec.FindAutoMerge("alice/portal", 7, sent)
					w.gh.repo.pr.Merged, w.gh.repo.pr.Open = merged, !merged
					if merged {
						w.gh.repo.pr.HeadSHA = sent
					}
					if github == "merged" {
						w.gh.repo.pr.MergeSHA = squashSHA
					}
					looked := false
					other := func() {
						looked = true
						gh := w.act.GitHub
						w.act.GitHub = w.gh
						in := w.in
						if merged {
							in.SHA = sent
						}
						ft.verdict = func(tasktier.Diff) string { return "" }
						res, err := w.act.judge(context.Background(), in)
						require.NoError(t, err)
						assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, res)
						assert.Empty(t, w.gh.repo.merges)
						assert.Empty(t, w.tasks.comments)
						w.act.GitHub = gh
					}
					if during == "the tier" {
						ft.verdict = func(tasktier.Diff) string { other(); return "" }
					} else {
						w.tasks.saying = other
					}
					require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
					require.True(t, looked)
					require.Len(t, w.tasks.comments, 1)
					assert.Contains(t, w.tasks.comments[0], "Look on GitHub whether it is merged")
					if merged {
						assert.Equal(t, attempt, *w.recs.rec.FindAutoMerge("alice/portal", 7, sent), "the attempt is as it was")
					} else {
						assert.Nil(t, w.recs.rec.Sent("alice/portal", 7, sent), "it was seen open: the attempt did not merge it")
					}

					// The task was told: the next look says what became of it.
					w.act.GitHub = w.gh
					in := w.in
					if merged {
						in.SHA = sent
					}
					res, err := w.act.judge(context.Background(), in)
					require.NoError(t, err)
					assert.Equal(t, ActionMerge, res.Action)
					require.Len(t, w.tasks.comments, 2)
					assert.Contains(t, w.tasks.comments[1], "auto-merged PR #7")
				})
			}
		}
	}
}

// Another look tells the task about this head, or GitHub's event said that the pull
// request is merged: the report of the attempt before says nothing now.
func TestReportUnreadable_SaysNothingBesideAnother(t *testing.T) {
	w, ft, now := unanswered(t, sha2)
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: "a conflict", At: *now, Telling: bson.NewObjectID()})
	require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")))

	w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, MergeSHA: squashSHA, At: *now})
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"), "it is known that it is merged")
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, ft.diffs)
}

// A report died while it held the pull request: the next one waits as long as a hold
// lasts and tells the task.
func TestReportUnreadable_AfterOneThatDied(t *testing.T) {
	w, _, now := unanswered(t, sha2)
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, w.recs.rec.HoldUnanswered("alice/portal", 7, bson.NewObjectID(), *now))
	require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")))
	assert.Empty(t, w.tasks.comments)
	*now = now.Add(3 * time.Minute)
	require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
	assert.Len(t, w.tasks.comments, 1)
}

// While the task is told that nobody knows how the merge ended, another look reads the pull
// request open: the call did not merge it. Who merges this head later is a person.
func TestReportUnreadable_SeenOpenWhileItTells(t *testing.T) {
	for _, below := range []bool{false, true} {
		w, _, _ := unanswered(t, sha1)
		if below {
			require.NoError(t, w.recs.rec.Settle(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: "no access", At: w.act.now()}))
		}
		w.tasks.saying = func() {
			w.act.GitHub = w.gh
			w.gh.repo.checks[0].Status = "in_progress" // a silent wait
			assert.Equal(t, ActionWait, w.run(t).Action)
			assert.Nil(t, w.recs.rec.Sent("alice/portal", 7, sha1))
			assert.True(t, w.recs.rec.UnansweredTold("alice/portal", 7, w.act.now()), "the hold is not of the call")
		}
		require.NoError(t, w.act.ReportUnreadable(tenant.Set(context.Background(), "u1"), w.in, "502"))
		assert.False(t, w.recs.rec.UnansweredTold("alice/portal", 7, w.act.now()))
		w.mergedByAPerson(sha1)

		assert.Equal(t, ActionIgnore, w.run(t).Action)
		require.Len(t, w.tasks.comments, 1)
		assert.Contains(t, w.tasks.comments[0], "Look on GitHub whether it is merged")
	}
}

// A report holds the pull request for a call at another head, and the call was forgotten
// since. The report of this head, which has a verdict already, is not lost: it waits.
func TestReportUnreadable_WaitsForTheReportOfAnotherHead(t *testing.T) {
	w, _, _ := unanswered(t, sha2)
	rec, now := w.recs.rec, w.act.now()
	require.NoError(t, rec.Settle(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: "no access", At: now}))
	by := bson.NewObjectID()
	require.NoError(t, rec.HoldUnanswered("alice/portal", 7, by, now))
	require.True(t, rec.NotMergedAt("alice/portal", 7, now))

	require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")))
	assert.Empty(t, w.tasks.comments)

	// The hold ends while it refuses this report.
	w.afterFind(2, func() { require.NoError(t, w.recs.rec.LeaveUnanswered(by)) })
	require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")))
	assert.Empty(t, w.tasks.comments)

	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	assert.Len(t, w.tasks.comments, 1)
}
