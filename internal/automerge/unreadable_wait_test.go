package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
)

// GitHub does not give the pull request, and the report of that has to wait. It is
// said once, by whatever its wait ends.
func TestWorkflow_TheUnreadableReportWaits(t *testing.T) {
	const why = "502"
	busy := func(w *world, at time.Time) {
		for n := range model.MaxAutoMerges {
			w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 100 + n, SHA: sha2, Outcome: model.AutoMergeMerging, At: at, Attempt: bson.NewObjectID()})
		}
	}
	for name, tc := range map[string]struct {
		before   func(w *world, at time.Time)
		onTry    func(w *world, try int)
		tries    int
		comments int
		again    bool // it was looked at because another pull request was settled
	}{
		"one of the 20 looks ends": {before: busy, tries: 3, comments: 1, onTry: func(w *world, try int) {
			if try == 3 {
				w.recs.rec.StopMerging(&w.recs.rec.AutoMerges[4])
			}
		}},
		"none of the 20 looks ends":           {before: busy, tries: 7, comments: 1},
		"the same, looked at for another one": {before: busy, tries: 7, comments: 1, again: true},
		"the head moved while the report waits": {before: busy, tries: 2, onTry: func(w *world, try int) {
			if try == 2 {
				w.act.GitHub, w.gh.repo.pr.HeadSHA = w.gh, sha2
			}
		}},
		"an earlier try of the report died": {tries: 7, comments: 1, before: func(w *world, at time.Time) {
			w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged,
				Reason: why + "; " + tasktier.UnavailableMark, At: at, Telling: bson.NewObjectID()})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, ft := tierWorld(t, "a.go")
			env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
			env.SetTestTimeout(time.Minute)
			w.act.Now = env.Now
			w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
			env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
				if in.PR != w.in.PR {
					return Result{Action: ActionMerge, Again: []Input{w.in}}, nil
				}
				return Result{}, unreadableErr()
			}, activityOptions())
			tries := 0
			env.RegisterActivityWithOptions(func(ctx context.Context, in Input, _ string) error {
				tries++
				if tries == 1 {
					tc.before(w, env.Now())
				}
				if tc.onTry != nil {
					tc.onTry(w, tries)
				}
				return w.act.ReportUnreadable(ctx, in, why)
			}, activity.RegisterOptions{Name: UnreadableActivity})
			in := w.in
			if tc.again {
				in.PR = 8
			}
			env.ExecuteWorkflow(Workflow, in)
			require.Error(t, env.GetWorkflowError(), "the pull request was not read")
			assert.Equal(t, tc.tries, tries)
			require.Len(t, w.tasks.comments, tc.comments)
			require.Len(t, ft.diffs, tc.comments)
			if tc.comments > 0 {
				assert.Contains(t, w.tasks.comments[0], why)
				assert.Equal(t, why, ft.diffs[0].Unavailable)
				assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
			}
		})
	}
}

// A merge was sent and GitHub did not answer. While the call may be going on the
// report waits, whichever head it was for; then GitHub says how it ended.
func TestReportUnreadable_AfterAMergeWithoutAnAnswer(t *testing.T) {
	const old = 3 * time.Minute
	for name, tc := range map[string]struct {
		sha        string
		ago        time.Duration
		unreadable bool
		waits      bool
		says       string
	}{
		"an earlier head, still open":               {sha: sha2, ago: old, says: "PR #7 not merged: 502"},
		"this head, still open":                     {sha: sha1, ago: old, says: "PR #7 not merged: 502"},
		"an earlier head, the call may be going on": {sha: sha2, ago: time.Minute, waits: true},
		"this head, the call may be going on":       {sha: sha1, ago: time.Minute, waits: true},
		"an earlier head, GitHub cannot be read":    {sha: sha2, ago: old, unreadable: true, says: "Look on GitHub whether it is merged"},
		"this head, GitHub cannot be read":          {sha: sha1, ago: old, unreadable: true, says: "Look on GitHub whether it is merged"},
		"it may be going on, GitHub cannot be read": {sha: sha1, ago: time.Minute, unreadable: true, waits: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, ft := tierWorld(t, "a.go")
			if !tc.waits {
				w.reserves("+a", "-a")
			}
			sent := model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: tc.sha, Outcome: model.AutoMergeMerging, Checks: 2, At: w.act.now().Add(-tc.ago).Truncate(time.Millisecond), Attempt: bson.NewObjectID()}
			w.recs.rec.SetAutoMerge(&sent)
			if tc.unreadable {
				w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
			}
			err := w.act.ReportUnreadable(context.Background(), w.in, "502")
			if tc.waits {
				require.True(t, reportWaits(err), "%v", err)
				assert.Empty(t, w.tasks.comments)
				assert.Empty(t, ft.diffs)
				return
			}
			require.NoError(t, err)
			again := "502"
			if tc.unreadable {
				again = "503"
			}
			require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, again))
			require.Len(t, w.tasks.comments, 1, "said once")
			assert.Contains(t, w.tasks.comments[0], tc.says)
			assert.Equal(t, "502", ft.diffs[0].Unavailable)
			if tc.unreadable {
				assert.Equal(t, sent, *w.recs.rec.FindAutoMerge("alice/portal", 7, tc.sha), "a later look finds the merge by it")
			}
		})
	}
}

// The merge went through and only its answer was lost: the look that could not read
// the pull request finishes it when GitHub answers again.
func TestReportUnreadable_FinishesTheMergeWithoutAnAnswer(t *testing.T) {
	for ago, waits := range map[time.Duration]bool{time.Minute: true, 3 * time.Minute: false} {
		w, ft := tierWorld(t, "a.go")
		w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Checks: 2, At: w.act.now().Add(-ago), Attempt: bson.NewObjectID()})
		w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
		err := w.act.ReportUnreadable(context.Background(), w.in, "502")
		if waits {
			require.True(t, reportWaits(err), "the look that sent it may still finish it")
			assert.Empty(t, w.tasks.comments)
			continue
		}
		require.NoError(t, err)
		require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
		assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
		assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
		assert.Empty(t, ft.diffs)
	}
}

// The attempt written last is the older one: the other may still be going on under it.
func TestReportUnreadable_WaitsForAnAttemptUnderAnOlderOne(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	entry := model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Attempt: bson.NewObjectID()}
	entry.At = w.act.now().Add(-time.Minute)
	top := entry
	top.At, top.Attempt, top.Under = w.act.now().Add(-time.Hour), bson.NewObjectID(), []model.AutoMerge{entry}
	w.recs.rec.SetAutoMerge(&top)
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
	require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")), "the look that sent it may still finish it")
	assert.Empty(t, w.tasks.comments)
}

// slowGitHub fails to open a repo, and something happens meanwhile.
type slowGitHub struct{ during func() }

func (g slowGitHub) Open(context.Context, string, bson.ObjectID, string) (Repo, error) {
	g.during()
	return nil, errors.New("503")
}

// Another look merges the pull request while GitHub fails for this one.
func TestReportUnreadable_MergedWhileGitHubFails(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	entry := model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha2, Outcome: model.AutoMergeMerging, At: w.act.now().Add(-3 * time.Minute), Attempt: bson.NewObjectID()}
	w.recs.rec.SetAutoMerge(&entry)
	w.act.GitHub = slowGitHub{during: func() {
		entry.Outcome, entry.SHA = model.AutoMergeMerged, sha1
		w.recs.rec.SetAutoMerge(&entry)
	}}
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"), "it is merged: nothing to report")
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, ft.diffs)
}

// The checks of a new head cannot be read while a merge of the head before it has no
// answer: the task is told when that call is too old to be going on.
func TestWorkflow_TheReportWaitsForAMergeOfTheHeadBefore(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	env.SetTestTimeout(time.Minute)
	w.act.Now = env.Now
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha2, Outcome: model.AutoMergeMerging, At: env.Now(), Attempt: bson.NewObjectID()})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, unreadableErr() }, activityOptions())
	env.RegisterActivityWithOptions(w.act.ReportUnreadable, activity.RegisterOptions{Name: UnreadableActivity})
	env.ExecuteWorkflow(Workflow, w.in)
	require.Error(t, env.GetWorkflowError())
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "PR #7 not merged")
	assert.Len(t, ft.diffs, 1)
}

// Another look tells the task about the same head: the report is not needed.
func TestReportUnreadable_AnotherLookIsBusyWithTheHead(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
	w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: "a conflict", At: w.act.now(), Telling: bson.NewObjectID()})
	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, ft.diffs)
}

// A look asked for while the report waits is not lost with the failed workflow.
func TestWorkflow_ALookAskedForWhileTheReportWaits(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	asked := false
	env.RegisterDelayedCallback(func() { asked = true; env.SignalWorkflow(lookSignal, nil) }, 2*time.Minute)
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
		if !asked {
			return Result{}, unreadableErr()
		}
		return Result{Action: ActionMerge}, nil
	}, activityOptions())
	env.RegisterActivityWithOptions(func(context.Context, Input, string) error {
		return temporal.NewNonRetryableApplicationError("wait", errTypeReportWaits, nil)
	}, activity.RegisterOptions{Name: UnreadableActivity})
	env.ExecuteWorkflow(Workflow, w.in)
	require.NoError(t, env.GetWorkflowError())
}
