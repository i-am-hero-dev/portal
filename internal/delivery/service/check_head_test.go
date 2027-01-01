package service

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prheads"
	"iamhero.dev/pkg/tenant"
)

// start is what start_review does with the commit c: the pull request it is tied to,
// and the refusal.
func (g *onGitHub) start(c string) (*model.PR, error) {
	d := g.w.rec("DEMO-1")
	pr, passed := d.PRForReview(sha(c))
	about := d.ClosedPRsOf(sha(c))
	if one := cmp.Or(pr, passed); one != nil {
		about = []*model.PR{one}
	}
	for _, p := range about {
		if err := g.w.svc.CheckHead(tenant.Set(g.w.t.Context(), "u1"), d.TaskID, p); err != nil {
			return nil, err
		}
	}
	if passed != nil {
		return nil, errors.New("passed")
	}
	return pr, nil
}

// GitHub sends "closed" after "reopened". The pull request is open, whatever the
// record made of it.
func TestService_HeadOfThePullRequest_ALateClose(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	g.down = false
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	g.answer(true)
	w.own(3, "reopened", "", "a")
	asked := g.asked
	w.own(3, "closed", "", "a")
	assert.Equal(t, asked+1, g.asked, "the only one is closed in the record: GitHub is asked")

	pr, err := g.start("a")
	require.ErrorContains(t, err, "has just changed")
	assert.Nil(t, pr, "no review starts that is tied to nothing")
	g.answer(false)
	assert.Empty(t, w.rec("DEMO-1").OwnPRs(), "GitHub can be behind")
	judged, down := 0, errors.New("down")
	a := &prheads.Activity{GitHub: g, Records: w.store, Moves: g.moves, Judge: func(context.Context, bson.ObjectID) error { judged++; return down }}
	in := prheads.Input{TenantID: "u1", TaskID: w.tasks["u1/DEMO-1"].ID.Hex(), Repo: "acme/app", Settled: true}
	require.ErrorContains(t, a.Run(t.Context(), in), "down")
	down = nil
	for range 2 {
		require.NoError(t, a.Run(t.Context(), in))
	}
	assert.Len(t, w.rec("DEMO-1").OwnPRs(), 1)
	assert.Equal(t, 2, judged, "a verdict that came meanwhile counts now, also after a failure")
	moved := len(g.moves.tasks)
	w.own(3, "closed", "", "a")
	w.own(3, "edited", "", "a")
	require.NoError(t, a.Run(t.Context(), in))
	assert.Equal(t, 3, judged, "another event opened it in the record")
	assert.Len(t, g.moves.tasks, moved)
	g.moves.tasks = g.moves.tasks[:1]
	pr, err = g.start("a")
	require.NoError(t, err)
	assert.Equal(t, 3, pr.Number)

	// The same once more, and only the push of the next commit is told.
	w.own(3, "closed", "", "a")
	g.heads[3] = "b"
	asked = g.asked
	w.force("a", "b")
	assert.Equal(t, asked+1, g.asked)
	_, err = g.start("b")
	require.ErrorContains(t, err, "has just changed", "also the new commit is not reviewed without its pull request")
	g.answer(true)
	assert.Len(t, g.moves.tasks, 2, "the new commit is reviewed")
	pr, err = g.start("b")
	require.NoError(t, err)
	assert.Equal(t, 3, pr.Number)
	_, err = g.start("a")
	require.ErrorContains(t, err, "passed")

	// This time it is closed.
	g.heads[3] = ""
	w.own(3, "closed", "", "b")
	g.answer(true)
	g.answer(true)
	assert.Empty(t, w.rec("DEMO-1").OwnPRs())
	assert.Equal(t, sha("b"), w.rec("DEMO-1").Branches[0].LastSHA, "the branch is not that of a closed pull request")
	assert.Len(t, g.moves.tasks, 2)
}

// An old event is sent again and names what was the last commit then. Until GitHub
// was read neither commit can be reviewed.
func TestService_HeadOfThePullRequest_AnOldEventAgain(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	g.down = false
	w.own(3, "opened", "", "a")
	w.own(3, "synchronize", "a", "b")
	w.own(3, "synchronize", "b", "a")
	g.answer(true)

	for range 2 { // however often it comes
		w.own(3, "synchronize", "a", "b")
		g.answer(false)
		for _, c := range []string{"a", "b"} {
			_, err := g.start(c)
			require.ErrorContains(t, err, "has just changed", c)
		}
	}
	g.answer(true)
	pr, err := g.start("a")
	require.NoError(t, err)
	assert.Equal(t, sha("a"), pr.HeadSHA)
	_, err = g.start("b")
	require.ErrorContains(t, err, "passed")
}

// Every event of a push is lost: the start of a review finds it out.
func TestService_CheckHead(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	w.own(3, "opened", "", "a")
	g.heads[3] = "b"
	_, err := g.start("a")
	require.ErrorContains(t, err, "no temporal", "nothing would put the record right")
	g.down = false
	asked := g.asked
	_, err = g.start("a")
	require.ErrorContains(t, err, "has just changed")
	assert.Equal(t, asked+1, g.asked)
	g.answer(true)
	_, err = g.start("b")
	require.NoError(t, err)

	g.fail = errors.New("502")
	_, err = g.start("b")
	require.ErrorContains(t, err, "GitHub did not answer")
	g.fail = delivery.ErrNoAccess
	_, err = g.start("b")
	require.ErrorContains(t, err, "iamhero cannot read pull request #3")
	g.w.svc.SetPRHeads(nil)
	g.fail = errors.New("not asked")
	_, err = g.start("b")
	require.NoError(t, err)
	g.w.svc.SetPRHeads(g)
	g.w.svc.SetLiveHeads(nil)
	g.fail, g.heads[3] = nil, "c"
	_, err = g.start("b")
	require.ErrorContains(t, err, "has just changed", "also where nothing puts the record right")
}

// The pull request is pointed at another branch at the same commit, and the event is
// lost or an older one comes after it.
func TestService_CheckHead_AnotherBase(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	g.down = false
	w.own(3, "opened", "", "a")
	g.answer(true)
	for _, base := range []string{"next", ""} { // away from the default branch and back
		g.base = base
		asked := g.asked
		_, err := g.start("a")
		require.ErrorContains(t, err, "has just changed")
		assert.Equal(t, asked+1, g.asked)
		g.answer(false)
		_, err = g.start("a")
		require.ErrorContains(t, err, "has just changed", "GitHub can be behind the events")
		g.answer(true)
		pr, err := g.start("a")
		require.NoError(t, err)
		assert.Equal(t, base, pr.Base)
	}
	g.base = "next"
	g.answer(true)
	w.own(3, "edited", "", "a") // from before it was pointed at next
	_, err := g.start("a")
	require.ErrorContains(t, err, "has just changed")
	g.answer(true)
	pr, err := g.start("a")
	require.NoError(t, err)
	assert.Equal(t, "next", pr.Base)
	assert.Empty(t, g.moves.tasks, "the commit is the same")
}
