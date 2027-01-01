package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
)

// the second task's pull request is squashed to main by hand with the subject edited to name
// the first task. The squash is the second task's work: the first task must not hold it, or closing the first task would
// wait for an ok of a commit it never had. The push and the close come in either order.
func TestSquash_AnEditedSubjectTiesNothing(t *testing.T) {
	squash := delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"}
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	for name, order := range map[string]func(w *branchWorld){
		"push then close": func(w *branchWorld) { w.push("main", squash); closeB(w) },
		"close then push": func(w *branchWorld) { closeB(w); w.push("main", squash) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
			order(w)
			assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")), "the subject ties nothing")
			assert.True(t, w.rec("DEMO-2").HasCommit(sha("s")), "the squash is the work of the pull request's task")
		})
	}
}

// A late or repeated close changes nothing more; a direct commit to main whose subject
// starts with a key, which no pull request was merged as, still ties its task.
func TestSquash_ADirectCommitStillTies(t *testing.T) {
	w := newBranchWorld(t)
	w.push("main", delivery.PushCommit{SHA: sha("d"), Message: "DEMO-1 hotfix"})
	w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	assert.True(t, w.rec("DEMO-1").HasCommit(sha("d")))
}

// closeMeanwhile is a store whose first look for a merge finds none and stores the close of
// the pull request right after it: the push read before the close was stored.
type closeMeanwhile struct {
	memStore
	close func()
}

func (c *closeMeanwhile) WithMerge(ctx context.Context, sha string) ([]model.Delivery, error) {
	if f := c.close; f != nil {
		c.close = nil
		f()
		return nil, nil
	}
	return c.memStore.WithMerge(ctx, sha)
}

// The push and the close at the same moment: the push finds no merge, the close finds no
// squash commit yet. The push looks once more after it wrote, and unties it.
func TestSquash_PushReadsBeforeTheCloseIsStored(t *testing.T) {
	w := newBranchWorld(t)
	store := &closeMeanwhile{memStore: w.store}
	store.close = func() {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	w.svc.cfg.Storage = store
	w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"})
	assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
}

// the second task's pull request merges into the first task's branch, not main: its merge commit is the first task's
// work there, and stays the first task's when that branch reaches main.
func TestSquash_AMergeIntoATaskBranchStays(t *testing.T) {
	w := newBranchWorld(t)
	w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "hero/DEMO-1", MergeSHA: sha("s")})
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("s"), Message: "Merge pull request #7"})
	w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "Merge pull request #7"})
	assert.True(t, w.rec("DEMO-1").HasCommit(sha("s")))
}

// DropSquash is called for a commit that another pull request into main was merged as. It
// takes out only a copy known to come from a message alone; what the record's own pull
// request merged or landed as, what a branch brought, and anything of a record older than
// the mark, stay.
func TestSquash_DropTakesOnlyWhatAMessageBrought(t *testing.T) {
	d := &model.Delivery{PRs: []model.PR{{Repo: "acme/app", Number: 3, LandedSHA: sha("l")}}}
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("l"), OnDefault: true, ByMessage: true})
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("b")})
	d.Land("acme/app", map[string]bool{sha("b"): true}, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("b"), OnDefault: true, ByMessage: true})
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("s"), OnDefault: true, ByMessage: true})
	d.PRs = append(d.PRs, model.PR{Repo: "acme/app", Number: 4, MergeSHA: sha("m")})
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("m"), OnDefault: true, ByMessage: true})
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("r"), OnDefault: true, ByMessage: true})
	d.AddCommit(&model.Commit{Repo: "acme/app", SHA: sha("r"), OnDefault: true})
	assert.False(t, d.DropSquash("acme/app", sha("m")), "merged as its own pull request")
	assert.False(t, d.DropSquash("acme/app", sha("r")), "first a message, then more than a message")
	assert.False(t, d.DropSquash("acme/app", sha("l")), "landed as its own pull request")
	assert.False(t, d.DropSquash("acme/app", sha("b")), "a branch brought it first; a message later does not change that")
	assert.False(t, d.DropSquash("other/app", sha("s")), "another repo")
	assert.True(t, d.DropSquash("acme/app", sha("s")), "only a message brought it")
	assert.False(t, d.DropSquash("acme/app", sha("s")), "a second time changes nothing")
}

// A record stored before the mark existed: its branch commit x decodes without it, and
// stays when the second task's pull request is later merged as x, in either order and on a replay.
func TestSquash_AnOldRecordKeepsItsBranchWork(t *testing.T) {
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("x"), BaseBranch: "main", MergeSHA: sha("x")})
	}
	mainPush := func(w *branchWorld) { w.push("main", delivery.PushCommit{SHA: sha("x"), Message: "fix: one"}) }
	for name, steps := range map[string][]func(*branchWorld){
		"close first":     {closeB, mainPush},
		"main push first": {mainPush, closeB},
		"close replayed":  {mainPush, closeB, closeB},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("x"), Message: "fix: one"})
			raw, err := bson.Marshal(bson.D{{Key: "repo", Value: "acme/app"}, {Key: "sha", Value: sha("x")}, {Key: "title", Value: "fix: one"}})
			require.NoError(t, err)
			var stored model.Commit // a commit as a record from before the mark holds it
			require.NoError(t, bson.Unmarshal(raw, &stored))
			w.store["u1"+w.tasks["u1/DEMO-1"].ID.Hex()].Commits = []model.Commit{stored}
			for _, step := range steps {
				step(w)
			}
			assert.True(t, w.rec("DEMO-1").HasCommit(sha("x")))
		})
	}
}

// With the close first, the push gives the squash to the pull request's own task, as when
// the push comes first.
func TestSquash_ThePullRequestsTaskGetsItInEitherOrder(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
	w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"})
	assert.True(t, w.rec("DEMO-2").HasCommit(sha("s")))
	assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
}

// a third task's branch takes main in after the squash. The squash's message names the first task, but
// it is the work of the second task's pull request: the sync ties it to the first task in no order.
func TestSquash_ABranchThatTakesMainIn(t *testing.T) {
	squash := delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up", Known: true}
	closeB := func(w *branchWorld) {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	sync := func(w *branchWorld) { w.push("hero/DEMO-3", squash) }
	main := func(w *branchWorld) { w.push("main", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"}) }
	for name, steps := range map[string][]func(*branchWorld){
		"after both":        {main, closeB, sync},
		"sync, main, close": {sync, main, closeB},
		"sync, close, main": {sync, closeB, main},
		"main, sync, close": {main, sync, closeB},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
			for _, step := range steps {
				step(w)
			}
			assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
		})
	}
}

// S1 through the rule that closes a task: the first task has an ok on its last commit and its pull
// request is merged. The edited squash of the second task asks nothing of it in either order, while
// real shared work (a commit of the first task is in the second task's pull request) still needs its ok.
func TestSquash_DemoOneClosesInEitherOrder(t *testing.T) {
	squash := delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up"}
	closeB := func(w *branchWorld, title string) {
		w.pull(delivery.PullRequest{Number: 7, Title: title, Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	closable := func(w *branchWorld) []string {
		w.now = w.now.Add(time.Minute)
		return release.NotClosable(&release.CloseFacts{
			Task:     &taskmodel.Task{Key: "DEMO-1", Status: taskmodel.StatusReview},
			Delivery: w.rec("DEMO-1"),
			Verdicts: []release.Verdict{{TaskKey: "DEMO-1", SHA: sha("a"), OK: true, At: w.now}},
		})
	}
	start := func(t *testing.T) *branchWorld {
		w := newBranchWorld(t)
		w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
		w.pull(delivery.PullRequest{Number: 3, Title: "fix: one", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main", MergeSHA: sha("m")})
		w.push("main", delivery.PushCommit{SHA: sha("m"), Message: "fix: one (#3)"})
		require.Empty(t, closable(w), "DEMO-1 closes before the squash")
		return w
	}
	t.Run("push then close", func(t *testing.T) {
		w := start(t)
		w.push("main", squash)
		closeB(w, "fix: two")
		assert.Empty(t, closable(w))
	})
	t.Run("close then push", func(t *testing.T) {
		w := start(t)
		closeB(w, "fix: two")
		w.push("main", squash)
		assert.Empty(t, closable(w))
	})
	t.Run("shared work", func(t *testing.T) {
		w := start(t)
		w.push("main", squash)
		w.lists(commit("c", "fix: one more (DEMO-1)"), commit("b", "fix: two (DEMO-2)"))
		closeB(w, "fix: two") // the first task holds the pull request: its work is in it
		assert.Contains(t, strings.Join(closable(w), "\n"), sha("s")[:8], "the squash of shared work needs DEMO-1's ok")
	})
}

// A commit that the first task's own branch brought is the first task's work, also when another pull
// request into main is later recorded as merged as it (a fast-forward by hand).
func TestSquash_ACommitOfTheTasksBranchStays(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("x"), Message: "fix: one"})
	w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("x"), BaseBranch: "main", MergeSHA: sha("x")})
	w.push("main", delivery.PushCommit{SHA: sha("x"), Message: "fix: one"})
	assert.True(t, w.rec("DEMO-1").HasCommit(sha("x")))
}

// A branch takes main in at the moment the second task's pull request closes: the branch push
// finds no merge, the close finds no copy yet. The push looks again after it wrote.
func TestSquash_ABranchPushReadsBeforeTheCloseIsStored(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "fix: one"})
	store := &closeMeanwhile{memStore: w.store}
	store.close = func() {
		w.pull(delivery.PullRequest{Number: 7, Title: "fix: two", Action: "closed", Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("s")})
	}
	w.svc.cfg.Storage = store
	w.push("hero/DEMO-3", delivery.PushCommit{SHA: sha("s"), Message: "DEMO-1 follow-up", Known: true})
	assert.False(t, w.rec("DEMO-1").HasCommit(sha("s")))
}
