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
	"iamhero.dev/internal/prheads"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

type movedHeads struct{ tasks []bson.ObjectID }

func (m *movedHeads) HeadMoved(ctx context.Context, id bson.ObjectID, _ string, _ []int) error {
	if tenant.Get(ctx) == "u1" {
		m.tasks = append(m.tasks, id)
	}
	return nil
}

// onGitHub are the last commits of the open pull requests as GitHub has them. The
// reads are asked for by the events and made by answer.
type onGitHub struct {
	w     *branchWorld
	moves *movedHeads
	heads map[int]string
	asked int
	down  bool
	fail  error
	base  string // of all of them
}

func (w *branchWorld) onGitHub(heads map[int]string) *onGitHub {
	g := &onGitHub{w: w, down: true, moves: &movedHeads{}, heads: heads}
	w.svc.SetLiveHeads(g)
	w.svc.SetPRHeads(g)
	return g
}

func (g *onGitHub) Head(_ context.Context, _, _ string, number int) (model.Live, error) {
	if g.fail != nil {
		return model.Live{}, g.fail
	}
	if g.heads[number] == "" {
		return model.Live{SHA: sha("0"), State: model.PRClosed}, nil
	}
	return model.Live{SHA: sha(g.heads[number]), State: model.PROpen, Base: g.base}, nil
}

func (g *onGitHub) Read(context.Context, bson.ObjectID, string) error {
	g.asked++
	if g.down {
		return errors.New("no temporal") // the webhook does not fail
	}
	return nil
}

func (g *onGitHub) answer(settled bool) {
	g.w.t.Helper()
	a := &prheads.Activity{GitHub: g, Records: g.w.store, Moves: g.moves}
	require.NoError(g.w.t, a.Run(g.w.t.Context(), prheads.Input{TenantID: "u1", TaskID: g.w.tasks["u1/DEMO-1"].ID.Hex(), Repo: "acme/app", Settled: settled}))
}

const ownBranch = "hero/DEMO-1"

// own is an event of a pull request of the task's own branch.
func (w *branchWorld) own(number int, action, before, head string) {
	w.t.Helper()
	pr := delivery.PullRequest{Number: number, Action: action, HeadBranch: ownBranch, HeadSHA: sha(head), BaseBranch: "main"}
	if before != "" {
		pr.Before = sha(before)
	}
	w.pull(pr)
}

// force is a push to the task's own branch that may be told out of order.
func (w *branchWorld) force(before, head string) {
	w.t.Helper()
	w.send(&delivery.Push{Before: sha(before), Forced: true, Ref: "refs/heads/" + ownBranch, Commits: []delivery.PushCommit{{SHA: sha(head), Message: "wip", At: w.now}}})
}

// reviewed says what a review of the commit is about: an open pull request (head),
// or one that has moved on from it (passed).
func (w *branchWorld) reviewed(c string) (head, passed bool) {
	pr, old := w.rec("DEMO-1").PRForReview(sha(c))
	return pr != nil, old != nil
}

func (w *branchWorld) headOf(number int) string {
	return w.rec("DEMO-1").FindPR("acme/app", number).HeadSHA
}

func TestService_PullRequest_TellsOfANewHead(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a", 4: "b"})
	w.own(3, "opened", "", "a")
	w.own(3, "edited", "", "a")
	assert.Equal(t, 2, g.asked, "each event may be of a commit that is not known")
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: "try/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	w.pull(delivery.PullRequest{Number: 4, Action: "synchronize", HeadBranch: "try/DEMO-1", HeadSHA: sha("b"), BaseBranch: "main"})
	assert.Equal(t, 2, g.asked, "not the task's own pull request")
	g.answer(true)
	assert.Empty(t, g.moves.tasks, "nothing was pushed to it")

	g.heads[3] = "c"
	w.own(3, "synchronize", "", "c")
	w.own(3, "synchronize", "", "c")
	g.answer(false)
	g.answer(true)
	assert.Equal(t, []bson.ObjectID{w.tasks["u1/DEMO-1"].ID}, g.moves.tasks, "once a push")
	asked := g.asked
	w.pull(delivery.PullRequest{Number: 3, Action: "closed", Merged: true, HeadBranch: ownBranch, HeadSHA: sha("d"), MergeSHA: sha("e"), BaseBranch: "main"})
	assert.Equal(t, asked, g.asked, "none is open any more")
}

// The events alone, told in the order of the pushes, already say what the head is.
func TestService_Push_MovesTheHeadOfThePullRequest(t *testing.T) {
	w := newBranchWorld(t)
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	w.push(ownBranch, delivery.PushCommit{SHA: sha("b"), Message: "wip"})
	head, passed := w.reviewed("a")
	assert.False(t, head)
	assert.True(t, passed, "a review of the replaced head is refused before the pull request event")
	head, _ = w.reviewed("b")
	assert.True(t, head)
	w.own(3, "synchronize", "a", "b")
	assert.Equal(t, sha("b"), w.headOf(3))

	w.own(3, "synchronize", "b", "c")
	assert.Equal(t, sha("c"), w.headOf(3), "the pull request event first")
	w.force("a", "b")
	assert.Equal(t, sha("c"), w.headOf(3), "a late event takes nothing back")
	w.force("c", "a")
	assert.Equal(t, sha("a"), w.headOf(3), "a forced push back to an earlier commit")
}

// Anybody can open a pull request from a fork with a branch of this name.
func TestService_HeadOfThePullRequest_OfAFork(t *testing.T) {
	w := newBranchWorld(t)
	w.own(3, "opened", "", "a")
	g := w.onGitHub(map[int]string{3: "a", 4: "c"})
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", Fork: true, HeadBranch: ownBranch, HeadSHA: sha("b"), BaseBranch: "main"})
	w.pull(delivery.PullRequest{Number: 4, Action: "synchronize", Fork: true, HeadBranch: ownBranch, Before: sha("a"), HeadSHA: sha("c"), BaseBranch: "main"})
	assert.Zero(t, g.asked)
	assert.Equal(t, sha("a"), w.headOf(3))
	assert.Equal(t, sha("c"), w.headOf(4))
	assert.Len(t, w.rec("DEMO-1").OwnPRs(), 1)
}

// A commit that was pushed while the pull request was closed was read by nobody.
func TestService_HeadOfThePullRequest_Reopened(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	w.own(3, "opened", "", "a")
	_, _, err := delivery.Change(tenant.Set(t.Context(), "u1"), w.store, &model.Delivery{TaskID: w.tasks["u1/DEMO-1"].ID}, func(d *model.Delivery) bool {
		d.PRs[0].State = "closed"
		return true
	})
	require.NoError(t, err)
	w.force("a", "b")
	g.heads[3] = "b"
	w.own(3, "reopened", "", "b")
	g.answer(true)
	assert.Equal(t, sha("b"), w.headOf(3))
	assert.Len(t, g.moves.tasks, 1)
}

// A branch that only names the task is not the task's pull request.
func TestService_Push_OfAnotherBranchMovesNothing(t *testing.T) {
	w := newBranchWorld(t)
	w.own(3, "opened", "", "a")
	g := w.onGitHub(map[int]string{3: "a"})
	w.push("try/DEMO-1", delivery.PushCommit{SHA: sha("b"), Message: "wip"})
	assert.Equal(t, sha("a"), w.headOf(3))
	assert.Zero(t, g.asked)
}

func TestCommits_OpenPulls(t *testing.T) {
	w := newBranchWorld(t)
	w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	w.lists(commit("b", "fix: two (DEMO-2)"))
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: "try/two", HeadSHA: sha("b"), BaseBranch: "main"})
	w.pull(delivery.PullRequest{Number: 5, Action: "opened", HeadBranch: "hero/DEMO-1", Fork: true, HeadSHA: sha("c"), BaseBranch: "main"})
	one, two := w.tasks["u1/DEMO-1"].ID, w.tasks["u1/DEMO-2"].ID
	got, err := w.svc.OpenPulls(tenant.Set(t.Context(), "u1"), []bson.ObjectID{one, two})
	require.NoError(t, err)
	repo := w.rec("DEMO-1").PRs[0].Repo
	assert.Equal(t, map[bson.ObjectID][]task.OpenPull{
		one: {{Repo: repo, Number: 3, Head: sha("a"), Own: true}}, two: {{Repo: repo, Number: 4, Head: sha("b")}},
	}, got)
	heads, err := w.svc.OpenHeads(tenant.Set(t.Context(), "u1"), []bson.ObjectID{one, two})
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]taskmodel.PullHeads{one: {Last: []string{sha("a")}, Replaced: map[string][]string{}}}, heads, "only those of the branch of the task")

	w.pull(delivery.PullRequest{Number: 3, Action: "synchronize", HeadBranch: "hero/DEMO-1", HeadSHA: sha("d"), BaseBranch: "main"})
	heads, err = w.svc.OpenHeads(tenant.Set(t.Context(), "u1"), []bson.ObjectID{one})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.PullHeads{Last: []string{sha("d")}, Replaced: map[string][]string{sha("a"): {sha("d")}}}, heads[one])
}

// The commits of a pull request are known in full only from where its branch
// began, and a forced push ends what is known.
func TestService_Push_TrailOfThePullRequest(t *testing.T) {
	w := newBranchWorld(t)
	open := func(head string) ([]string, bool) {
		w.pull(delivery.PullRequest{Number: 3, Action: "synchronize", HeadBranch: "hero/DEMO-1", HeadSHA: sha(head), BaseBranch: "main"})
		d := w.rec("DEMO-1")
		return d.Trail(d.OwnPRs()[0])
	}
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"}, delivery.PushCommit{SHA: sha("b"), Message: "wip"})
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("c"), Message: "wip"})
	shas, whole := open("c")
	assert.True(t, whole)
	assert.Equal(t, []string{sha("c"), sha("b"), sha("a")}, shas)

	w.send(&delivery.Push{Before: sha("c"), Forced: true, Ref: "refs/heads/hero/DEMO-1", Commits: []delivery.PushCommit{{SHA: sha("d"), Message: "again", At: w.now}}})
	shas, whole = open("d")
	assert.False(t, whole, "what it was put on is not told")
	assert.Equal(t, []string{sha("d")}, shas)

	w.push("hero/DEMO-2", delivery.PushCommit{SHA: sha("e"), Message: "of others", Known: true}, delivery.PushCommit{SHA: sha("f"), Message: "wip"})
	d := w.rec("DEMO-2")
	assert.False(t, d.Commits[0].Start, "the branch began with commits that were known")
}
