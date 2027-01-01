package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prheads"
	"iamhero.dev/pkg/tenant"
)

// The gate judges by the record what a verdict or a check asked for. When the record
// was wrong at that moment, nothing else would ask again.
func TestService_HeadOfThePullRequest_TheMergeIsLookedAtAgain(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	g.down = false
	var judged []string // the head and the branch in the record, at each look
	fails := error(nil)
	a := &prheads.Activity{GitHub: g, Records: w.store, Moves: g.moves, Judge: func(context.Context, bson.ObjectID) error {
		d := w.rec("DEMO-1")
		judged = append(judged, d.PRs[0].HeadSHA+" "+d.Branches[0].LastSHA)
		return fails
	}}
	read := func(settled bool) error {
		return a.Run(t.Context(), prheads.Input{TenantID: "u1", TaskID: w.tasks["u1/DEMO-1"].ID.Hex(), Repo: "acme/app", Settled: settled})
	}
	once := func(why string) {
		t.Helper()
		judged = nil
		require.NoError(t, read(false))
		assert.Empty(t, judged, why)
		require.NoError(t, read(true))
		require.NoError(t, read(true))
		assert.Equal(t, []string{sha("a") + " " + sha("a")}, judged, why)
	}
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	w.force("a", "b")
	require.NoError(t, read(false))
	g.heads[3] = "b"
	require.NoError(t, read(true))
	assert.Empty(t, judged, "a new commit is judged by its checks, and has none yet")
	w.own(3, "synchronize", "b", "c") // told before the push
	g.heads[3] = "c"
	require.NoError(t, read(false))
	w.force("b", "c")
	require.NoError(t, read(true))
	assert.Empty(t, judged, "in this order too")
	g.heads[3] = "a"
	w.force("c", "a")
	once("away and back")

	w.force("a", "b") // the first push once more; the ok on a comes now
	assert.Equal(t, sha("b"), w.rec("DEMO-1").PRs[0].HeadSHA)
	once("GitHub put the record right")
	w.force("a", "b")
	w.force("b", "a")
	once("another event put it right")
	w.force("0", "b") // the head stays, only the branch is wrong
	assert.Equal(t, sha("a"), w.rec("DEMO-1").PRs[0].HeadSHA)
	once("the branch was wrong")
	w.force("0", "b")
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	once("the branch was wrong and an event put it right")

	judged = nil
	w.force("a", "b")
	fails = errors.New("down")
	require.ErrorContains(t, read(true), "down")
	fails = nil
	require.NoError(t, read(true))
	assert.Len(t, judged, 2, "a look that failed is tried again")
	w.own(3, "edited", "", "a")
	require.NoError(t, read(true))
	assert.Len(t, judged, 2, "nothing changed")

	w.own(3, "synchronize", "a", "b")
	w.own(3, "synchronize", "b", "a")
	once("the pull request alone told of it")
	edited := delivery.PullRequest{Action: "edited", Number: 3, HeadBranch: ownBranch, HeadSHA: sha("a"), BaseBranch: "next"}
	w.pull(edited)
	g.base = "next"
	once("another base")
	edited.BaseBranch = "main"
	w.pull(edited)
	g.base = ""
	once("the default branch again")
}

// ofTask is a store that is asked for the record of one task only.
type ofTask struct{ delivery.Storage }

func (ofTask) WithOpenPRs(context.Context, bson.ObjectID) ([]model.Delivery, error) {
	return nil, errors.New("not of a project")
}

// looks are the commits that the auto-merge was asked to look at.
type looks struct{ at []string }

func (l *looks) Again(_ context.Context, req delivery.AutoMergeRequest) error { //nolint:gocritic // the interface
	l.at = append(l.at, req.SHA)
	return nil
}

func TestService_HeadOfThePullRequest_AnOKWhileAnOldPushIsInTheRecord(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	g.down = false
	l := &looks{}
	prs := &automerge.OpenPRs{Records: ofTask{Storage: w.store}, Start: l}
	a := &prheads.Activity{GitHub: g, Records: w.store, Moves: g.moves, Judge: prs.Task}
	task := w.tasks["u1/DEMO-1"].ID
	ctx := tenant.Set(t.Context(), "u1")
	settle := func() {
		t.Helper()
		for _, settled := range []bool{false, true} {
			require.NoError(t, a.Run(t.Context(), prheads.Input{TenantID: "u1", TaskID: task.Hex(), Repo: "acme/app", Settled: settled}))
		}
	}
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	w.force("a", "b")
	w.force("b", "a")
	settle()

	l.at = nil
	w.force("a", "b") // the old push once more
	require.NoError(t, prs.Task(ctx, task), "the ok on a")
	assert.Equal(t, []string{sha("b")}, l.at, "the gate ignores it: GitHub has a")
	settle()
	assert.Equal(t, []string{sha("b"), sha("a")}, l.at, "without another event")
	settle()
	assert.Len(t, l.at, 2)
}
