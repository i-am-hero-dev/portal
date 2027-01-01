package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

const toldMerged = "auto-merged PR #7 after 2 checks passed"

// noAnswer is a world whose merge call got no answer, three minutes ago. merged: GitHub
// did merge.
func noAnswer(t *testing.T, w *world, merged bool) {
	t.Helper()
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return at }
	w.gh.repo.lost = errors.New("connection reset")
	if !merged {
		w.gh.repo.during = func() { w.gh.repo.pr = okPR() }
	}
	_, err := w.act.Run(context.Background(), w.in)
	require.ErrorContains(t, err, "connection reset")
	w.gh.repo.lost, w.gh.repo.during = nil, nil
	at = at.Add(3 * time.Minute)
}

func (w *world) mergedByAPerson(sha string) {
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.HeadSHA, w.gh.repo.pr.MergeSHA = true, false, sha, squashSHA
}

// GitHub merged and its answer was lost. The looks after it have no access and say
// other things; the one that can read the pull request knows that the merge was ours.
func TestMerge_NoAnswerThenAnotherVerdict(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	noAnswer(t, w, true)
	for _, why := range []string{"", ": the App is suspended"} {
		w.gh.openErr = ErrNoAccess
		if why != "" {
			w.gh.openErr = errors.Join(ErrNoAccess, errors.New(why))
		}
		assert.Equal(t, ActionBlock, w.run(t).Action)
		assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
	}
	require.Len(t, w.tasks.comments, 2)
	w.gh.openErr = nil

	assert.Equal(t, ActionMerge, w.run(t).Action)
	w.run(t)

	require.Len(t, w.tasks.comments, 3, "said once")
	assert.Equal(t, toldMerged, w.tasks.comments[2])
	e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	assert.Equal(t, model.AutoMergeMerged, e.Outcome)
	assert.Empty(t, e.Under)
	assert.Len(t, w.gh.repo.merges, 1)
}

// The call did not merge: a look after it finds the pull request open, whatever it says
// about it. A person who merges the head later is not iamhero.
func TestMerge_SeenOpenThenMergedByAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		below bool // the call lies below a verdict
		look  func(w *world)
		found Action
	}{
		"a verdict":                         {below: true, look: func(w *world) { w.gh.repo.pr.Draft = true }, found: ActionBlock},
		"a silent wait":                     {below: true, look: func(w *world) { w.gh.repo.checks[0].Status = "in_progress" }, found: ActionWait},
		"a silent wait, no verdict before":  {look: func(w *world) { w.gh.repo.checks[0].Status = "in_progress" }, found: ActionWait},
		"another head, then this one again": {below: true, look: func(w *world) { w.gh.repo.pr.HeadSHA = sha2 }, found: ActionIgnore},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			noAnswer(t, w, false)
			if tc.below {
				w.gh.openErr = ErrNoAccess
				w.run(t)
				w.gh.openErr = nil
			}
			tc.look(w)
			assert.Equal(t, tc.found, w.run(t).Action)
			w.mergedByAPerson(sha1)

			assert.Equal(t, ActionIgnore, w.run(t).Action)
			assert.NotContains(t, w.tasks.comments, toldMerged)
		})
	}
}

// The look began while the call could go on: GitHub may have merged after it was read.
func TestMerge_SeenOpenTooEarly(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	noAnswer(t, w, true)
	merged, end := w.gh.repo.pr, w.act.now()
	at := end.Add(-2 * time.Minute) // one minute after the call
	w.act.Now = func() time.Time { return at }
	w.gh.repo.pr = okPR()
	w.gh.repo.pr.Draft = true
	w.gh.repo.reading = func() { at = end } // GitHub is slow, the verdict comes after the two minutes
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.gh.repo.pr = merged

	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, toldMerged, w.tasks.comments[1])
}

// A late look at the head of the lost answer finds that a newer head was merged.
func TestMerge_AnotherHeadWasMerged(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	noAnswer(t, w, false)
	w.gh.openErr = ErrNoAccess
	w.run(t)
	w.gh.openErr = nil
	w.mergedByAPerson(sha2)

	assert.Equal(t, ActionIgnore, w.run(t).Action)
	assert.NotContains(t, w.tasks.comments, toldMerged)
}

func TestReportUnreadable_FinishesAMergeBelowAVerdict(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	noAnswer(t, w, true)
	w.gh.openErr = ErrNoAccess
	w.run(t)
	w.gh.openErr = nil

	for range 2 {
		require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	}
	require.Len(t, w.tasks.comments, 2)
	assert.Equal(t, toldMerged, w.tasks.comments[1])
}

// The report itself: it could read the pull request, open, or it could not.
func TestReportUnreadable_KeepsTheMergeOnlyWhileItsEndIsUnknown(t *testing.T) {
	for _, readable := range []bool{true, false} {
		w, _ := tierWorld(t, "a.go")
		noAnswer(t, w, false)
		w.gh.openErr = ErrNoAccess
		w.run(t)
		if readable {
			w.gh.openErr = nil
		}
		require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
		want := "PR #7: a merge was sent to GitHub and got no answer, and the PR cannot be read now."
		if readable {
			want = "PR #7 not merged: 502"
		}
		assert.Contains(t, w.tasks.comments[1], want)
		assert.Equal(t, readable, w.recs.rec.Sent("alice/portal", 7, sha1) == nil)
	}
}

func TestDropWaiting_KeepsAnUnansweredMerge(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	noAnswer(t, w, true)
	require.NoError(t, w.recs.rec.Settle(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix, At: w.act.now()}))

	w.act.dropWaiting(context.Background(), w.in)

	require.Len(t, w.recs.rec.AutoMerges, 1)
	assert.Equal(t, model.AutoMergeMerging, w.recs.rec.AutoMerges[0].Outcome)
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{toldMerged}, w.tasks.comments)
}

// The report comes when the pull request is at another head: it has nothing to say, but
// the call at this head did not merge.
func TestReportUnreadable_ForgetsTheMergeAtAnotherHead(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	noAnswer(t, w, false)
	w.gh.repo.pr.HeadSHA = sha2
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	assert.Empty(t, w.tasks.comments)
	w.mergedByAPerson(sha1)

	assert.Equal(t, ActionIgnore, w.run(t).Action)
	assert.Empty(t, w.tasks.comments)
}

// GitHub's event said that the pull request is merged, and nobody can read it now: the
// report never says that it is not. A merge at the head of our call was ours.
func TestReportUnreadable_TheEventCameFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		merged string
		call   bool
		open   bool // GitHub was read just before the merge
		said   []string
	}{
		"our head":                               {merged: sha1, call: true, said: []string{toldMerged}},
		"another head":                           {merged: sha2, call: true},
		"no call of iamhero":                     {merged: sha1},
		"no call of iamhero, read as open":       {merged: sha1, open: true},
		"an old call of iamhero, read as open":   {merged: sha1, call: true, open: true},
		"another head, read as open just before": {merged: sha2, call: true, open: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := tierWorld(t, "a.go")
			if tc.call {
				noAnswer(t, w, false)
			}
			w.gh.openErr = ErrNoAccess
			w.run(t)
			w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, HeadSHA: tc.merged, MergeSHA: squashSHA, At: w.act.now()})
			before := len(w.tasks.comments)
			if tc.open {
				w.gh.openErr = nil
				require.True(t, w.gh.repo.pr.Open)
			}

			require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))

			assert.Equal(t, tc.said, append([]string(nil), w.tasks.comments[before:]...))
		})
	}
}
