package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
)

// Real shared work: the first task has a commit in the second one's pull request, so its record holds that
// pull request; the squash of it stays the first one's too, in either order. A title that names
// the task is no work of it.
func TestSquash_SharedWorkStays(t *testing.T) {
	push := func(w *branchWorld) { w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 and two"}) }
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "DEMO-1 DEMO-2", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	for name, steps := range map[string][]func(*branchWorld){"push first": {push, closeB}, "close first": {closeB, push}} {
		for work, shared := range map[string]bool{"fix: one (DEMO-1)": true, "fix: like in DEMO-1": false} {
			t.Run(name+", "+work, func(t *testing.T) {
				w := newBranchWorld(t)
				w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: other"})
				w.lists(commit("c", work), commit("b", "fix: two (DEMO-2)"))
				for _, step := range steps {
					step(w)
				}
				assert.Equal(t, shared, w.rec("DEMO-1").HasCommit(sha("s")))
			})
		}
	}
}

// The branch of the pull request names no task, only its commit does. No record has the
// pull request when its close comes, so the read of its commits takes the squash out of
// the task that only the edited subject names, and that task is looked at.
func TestSquash_OnlyTheCommitsNameTheTask(t *testing.T) {
	push := func(w *branchWorld) { w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"}) }
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "a cart", Action: "closed", Merged: true, HeadBranch: "feature/cart", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	for name, steps := range map[string][]func(*branchWorld){"push first": {push, closeB}, "close first": {closeB, push}, "close twice": {push, closeB, closeB}} {
		t.Run(name, func(t *testing.T) {
			w, looks := newBranchWorld(t), &askedLooks{}
			w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
			w.pull(delivery.PullRequest{Number: 3, Title: "fix: one", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main", MergeSHA: sha("m")})
			r := &readAtOnce{w: w, looks: looks, list: []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}}
			w.svc.SetPRTasks(r)
			for _, step := range steps {
				step(w)
			}
			assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")), "only the edited subject names it")
			assert.True(t, w.rec("DEMO-2").HasCommit(sha("s")), "its commit is in the pull request")
			assert.Equal(t, name != "close first", slices.Contains(looks.tasks, w.rec("DEMO-1").TaskID), "it may have waited for that commit only")
		})
	}
}

// The push of main comes while the commits of the pull request are read: it finds no merge
// on record and ties the task that the subject names, and the end of that read unties it.
func TestSquash_ThePushComesDuringTheRead(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
	during := false
	r := &readAtOnce{w: w, looks: &askedLooks{}, list: []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}}
	r.during = func() {
		w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"})
		during = w.rec("DEMO-1").HasCommit(sha("s"))
	}
	w.svc.SetPRTasks(r)
	w.pull(delivery.PullRequest{Number: 7, Title: "a cart", Action: "closed", Merged: true, HeadBranch: "feature/cart", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	assert.True(t, during, "the push tied it")
	assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
	assert.True(t, w.rec("DEMO-2").HasCommit(sha("s")))
}

// A merge by rebase: the commit that the pull request was merged as is the last one of the
// branch made anew, here a commit of the first task. It stays the work of both, in either order.
func TestSquash_ARebaseMergeKeepsTheSharedCommit(t *testing.T) {
	push := func(w *branchWorld) { w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "fix: one (DEMO-1)"}) }
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("c"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	for name, steps := range map[string][]func(*branchWorld){"push first": {push, closeB}, "close first": {closeB, push}} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			w.lists(commit("b", "fix: two (DEMO-2)"), commit("c", "fix: one (DEMO-1)"))
			for _, step := range steps {
				step(w)
			}
			for _, key := range []string{"DEMO-1", "DEMO-2"} {
				assert.True(t, w.rec(key).HasCommit(sha("s")), key)
			}
		})
	}
}

// The look at the task fails after its record was saved: the next run asks for it again,
// because the commit stays there, as a mention, until then.
func TestSquash_TheLookIsAskedForAgain(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
	w.pull(delivery.PullRequest{Number: 3, Title: "fix: one", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main", MergeSHA: sha("m")})
	w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"})
	w.svc.SetPRTasks(&readAtOnce{w: w, closes: &failsOnce{askedLooks: looks, task: w.rec("DEMO-1").TaskID}, list: []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}})
	pr := delivery.PullRequest{Installation: heroInstall, Repo: "acme/app", DefaultBranch: "main", Number: 7, Title: "a cart", State: "closed", Action: "closed", Merged: true, HeadBranch: "feature/cart", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")}
	require.Error(t, w.svc.PullRequest(t.Context(), &pr))
	kept := w.rec("DEMO-1").Commits
	i := slices.IndexFunc(kept, func(c model.Commit) bool { return c.SHA == sha("s") }) //nolint:gocritic // a few
	require.GreaterOrEqual(t, i, 0)
	assert.True(t, kept[i].Mention, "it holds nothing meanwhile")
	require.NoError(t, w.svc.PullRequest(t.Context(), &pr))
	assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
	assert.Contains(t, looks.tasks, w.rec("DEMO-1").TaskID)
}

// failsOnce fails the first look at one task.
type failsOnce struct {
	*askedLooks
	task   bson.ObjectID
	failed bool
}

func (l *failsOnce) Look(ctx context.Context, id bson.ObjectID) error {
	if id == l.task && !l.failed {
		l.failed = true
		return errors.New("no look")
	}
	return l.askedLooks.Look(ctx, id)
}
