package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/pkg/tenant"
)

func TestPRTasks_BothWaitAndBothClose(t *testing.T) {
	w, r := sharedWorld(t)
	assert.Equal(t, 1, w.open("DEMO-1"), "its commit is in it")
	assert.Equal(t, 1, w.open("DEMO-2"))
	assert.Equal(t, sha("a"), w.rec("DEMO-1").PRs[0].Work)
	assert.Empty(t, w.rec("DEMO-2").PRs[0].Work, "all of it is the work of the branch's task")
	assert.Empty(t, r.looks.tasks)

	require.NoError(t, w.svc.UntieStray(t.Context()))
	assert.Equal(t, 1, w.open("DEMO-1"), "a start leaves it")

	w.merged(4, "hero/DEMO-2", "b", "c")
	for _, key := range []string{"DEMO-1", "DEMO-2"} {
		_, all := w.rec(key).AllMerged()
		assert.True(t, all, key)
		assert.Contains(t, r.looks.tasks, w.tasks["u1/"+key].ID, key)
	}
}

func TestPRTasks_AMentionTiesNothing(t *testing.T) {
	w, r := newBranchWorld(t), &readAtOnce{looks: &askedLooks{}, list: []prcommits.Commit{commit("b", "DEMO-2: x (DEMO-1 at 15:35) (DEMO-2)\n\nas in (DEMO-1)")}}
	r.w = w
	w.svc.SetPRTasks(r)
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", Title: "x (DEMO-1)", Body: "(DEMO-1)", HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main"})
	assert.Len(t, w.store, 1, "DEMO-1 has no record")
	assert.Equal(t, 1, w.open("DEMO-2"))
}

// A branch that collects merged pull requests, such as staging: the squash of the pull
// request of the first task in it repeats its title, and that pull request held the task already.
func TestPRTasks_TheSquashOfAnotherPullRequestTiesNothing(t *testing.T) {
	w, r := newBranchWorld(t), &readAtOnce{looks: &askedLooks{}, list: []prcommits.Commit{commit("a", "fix: one (DEMO-1) (#3)"), commit("b", "Merge pull request #5 from acme/hero/DEMO-1\n\nfix: one (DEMO-1)")}}
	r.w = w
	w.svc.SetPRTasks(r)
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", Title: "staging to main", HeadBranch: "staging", HeadSHA: sha("b"), BaseBranch: "main"})
	assert.Empty(t, w.store, "DEMO-1 does not wait for the pull request of staging")
	assert.Equal(t, 1, r.reads, "the list was read")
}

func TestPRTasks_MergedWhileTheListIsRead(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	r := &readAtOnce{w: w, looks: looks, list: []prcommits.Commit{commit("a", "fix: one (DEMO-1)"), commit("b", "x")}}
	w.shared("opened", "b")
	w.svc.SetPRTasks(r)
	r.live = &model.Live{SHA: sha("b"), State: model.PRMerged}
	r.during = func() {
		w.svc.SetPRTasks(nil) // the merge is told to the webhook, its own read comes later
		w.merged(4, "hero/DEMO-2", "b", "c")
	}
	w.shared("synchronize", "b")
	w.svc.SetPRTasks(r)
	_, all := w.rec("DEMO-1").AllMerged()
	assert.Equal(t, []string{sha("a"), sha("b")}, w.rec("DEMO-1").PRs[0].Commits, "what went in, as the parents tell")
	assert.True(t, all, "tied as merged, though the event said open")
	assert.Contains(t, looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

func TestPRTasks_AForcedPushTakesTheCommitOut(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	r.looks.tasks = nil // it still waits for the other one

	r.list = []prcommits.Commit{commit("d", "fix: two (DEMO-2)")}
	w.shared("synchronize", "d")
	assert.Zero(t, w.open("DEMO-1"))
	assert.Equal(t, 1, w.open("DEMO-2"))
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

func TestPRTasks_AListThatDoesNotTellAll(t *testing.T) {
	w, r := sharedWorld(t)
	r.list = []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}
	w.shared("synchronize", "d")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"), "from before the push: nothing is changed")

	r.list, r.past = long("x")
	r.more = 1
	w.shared("synchronize", "d")
	assert.False(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"), "cut off: its commit may be further on")
}

func TestPRTasks_NotReadForAFork(t *testing.T) {
	w := newBranchWorld(t)
	r := &readAtOnce{w: w, looks: &askedLooks{}}
	w.svc.SetPRTasks(r)
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", Fork: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main"})
	assert.Zero(t, r.reads)
}

// The merge is told to nobody: a start finds out.
func TestPRTasks_ALostMergeIsFoundByAStart(t *testing.T) {
	w, r := sharedWorld(t)
	r.live = &model.Live{SHA: sha("b"), State: model.PRMerged}
	require.NoError(t, w.svc.UntieStray(t.Context()))
	for _, key := range []string{"DEMO-1", "DEMO-2"} {
		merged, all := w.rec(key).AllMerged()
		assert.True(t, all, key)
		assert.Equal(t, sha("c"), merged[0].MergeSHA, key)
		assert.Contains(t, r.looks.tasks, w.tasks["u1/"+key].ID, key)
	}
}

// The branch names no task, and the event that ties it is from before the merge.
func TestPRTasks_ALateEventOfABranchWithoutATask(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	r := &readAtOnce{w: w, looks: looks, list: []prcommits.Commit{commit("a", "fix: one (DEMO-1)")}, live: &model.Live{SHA: sha("a"), State: model.PRMerged}}
	w.svc.SetPRTasks(r)
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: "cart", HeadSHA: sha("9"), BaseBranch: "main"})
	assert.Zero(t, w.open("DEMO-1"))
	assert.Len(t, looks.tasks, 1)
	assert.Equal(t, sha("c"), w.rec("DEMO-1").PRs[0].MergeSHA)
	assert.True(t, w.rec("DEMO-1").HasCommit(sha("c")), "a deploy finds the task by it")
}

// The commit was taken out just before the merge: the merge is not the one of that task.
func TestPRTasks_TakenOutAndMergedAtOnce(t *testing.T) {
	w, r := sharedWorld(t)
	r.list = []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.Empty(t, w.rec("DEMO-1").PRs)
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-2"].ID)
	assert.NotContains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

// The look at a freed task fails: the next try still knows that it has to be asked for.
func TestPRTasks_AFailedLookIsAskedForAgain(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	r.looks.err = errors.New("no temporal")
	r.list = []prcommits.Commit{commit("d", "fix: two (DEMO-2)")}
	p := model.PR{Repo: "acme/app", Number: 4, State: model.PROpen, Branch: "hero/DEMO-2", HeadSHA: sha("d")}
	ctx, project := tenant.Set(t.Context(), "u1"), w.tasks["u1/DEMO-1"].ProjectID
	r.looks.tasks = nil
	require.ErrorContains(t, r.Read(ctx, project, "DEMO", &p), "no temporal")
	assert.Zero(t, w.open("DEMO-1"), "it does not wait any more")
	r.looks.err = nil
	require.NoError(t, r.Read(ctx, project, "DEMO", &p))
	assert.Len(t, r.looks.tasks, 2)
	assert.Len(t, w.rec("DEMO-1").PRs, 1)
}

// A start has every open pull request read once. One that only a title tied so far can
// have a commit of the task: until that is known the task waits.
func TestPRTasks_AStartReadsTheOpenOnes(t *testing.T) {
	for name, tt := range map[string]struct {
		message string
		open    int
	}{
		"with a commit of DEMO-1": {"fix: both (DEMO-1, DEMO-2)", 1},
		"without one":             {"fix: two (DEMO-2)", 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, looks := strayWorld(t, model.PR{Repo: "acme/app", Number: 3, State: model.PRMerged, Branch: "hero/DEMO-1", HeadSHA: sha("a")})
			w.shared("opened", "b")
			r := &readAtOnce{w: w, looks: looks, list: []prcommits.Commit{commit("b", tt.message)}}
			w.svc.SetPRTasks(later{r})
			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, 1, w.open("DEMO-1"), "not read yet")
			assert.Empty(t, looks.tasks)
			w.svc.SetPRTasks(r)
			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, 1, r.reads, "it is on two records")
			assert.Equal(t, tt.open, w.open("DEMO-1"))
			assert.Len(t, looks.tasks, 1-tt.open)
		})
	}
}

// later has nothing read yet.
type later struct{ *readAtOnce }

func (later) Read(context.Context, bson.ObjectID, string, *model.PR) error { return nil }

func (later) ReadIfNew(context.Context, bson.ObjectID, string, *model.PR) error { return nil }
