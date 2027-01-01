package temporal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logmask"
)

func TestScan_ARewrittenHistory(t *testing.T) {
	r := newRig(t)
	r.push(shop, "c", starts) // b, which was read, is gone
	r.gone(shop, "b", "c")
	r.stands(shop, "c", true, nil)
	before := r.on("b", "x")
	r.step(before)
	r.ends() // and no move of a checkpoint
	require.Len(t, r.scan().Problems, 1)
	assert.True(t, r.passable(before, 0), "a person looks and lets it go on")
}

func TestScan_SwitchedOff(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	off := r.on("a", "x")
	off.EveryDays, off.Offs, off.Version = 0, 1, 2
	r.step(r.on("a", "x"))
	r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() { r.holds(off) })
	r.lists(shop, "a", "b", "b")
	r.takesFindings()
	// Both are offered as of before it was off, and the store refuses them:
	// TestMongo_ALateCheckpointIsRefused, TestMongo_ALateResultIsRefused.
	r.store.EXPECT().Move(alice, r.id, 0, shop, sha("a"), sha("b")).Return(secscan.ErrMoved).Once()
	r.refuses()
	assert.Zero(t, r.scan().Offs)
	assert.Zero(t, r.told, "no result after it was turned off")
	r.store.EXPECT().On(mock.Anything).Return([]model.Scan{*off}, nil).Once()
	due, err := r.scans.Due(r.ctx)
	require.NoError(t, err)
	assert.Empty(t, due)

	r.push(shop, "c", starts)
	r.lists(shop, "a", "c", "b", "c")
	again := r.on("a", "x")
	again.EveryDays, again.Offs, again.Version = 1, 1, 3
	r.step(again)
	r.takesFindings()
	r.store.EXPECT().Move(alice, r.id, 1, shop, sha("a"), sha("c")).Return(nil).Once()
	r.ends()
	r.scan()
	assert.Equal(t, []string{"b exec b.go", "c exec c.go"}, r.found(), "it goes on where it stopped")
}

func TestScan_ARepoWithoutAccess(t *testing.T) {
	r := newRig(t)
	r.git.opens(r.id, site, nil, secscan.ErrNoAccess)
	s := r.on("", "")
	r.step(s)
	r.moves(shop, "", "a")
	r.ends()
	res := r.scan()
	assert.Equal(t, []model.Problem{{Repo: site, Why: "the iamhero GitHub App cannot read this repo"}}, res.Problems)
	s.Last = res
	assert.Equal(t, 7*24*time.Hour, s.Next().Sub(res.StartedAt))
}

func TestScan_TwoFilesWithAHiddenName(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.lists(shop, "a", "b", "b")
	c := r.git.commits[sha("b")]
	c.Files = append(c.Files, c.Files[0])
	c.Files[0].Path = "backup/" + logmask.ShapeSamples()[3] + ".go"
	c.Files[1].Path = "backup/" + logmask.ShapeSamples()[3] + "x.go"
	r.step(r.on("a", "x"))
	r.takesFindings()
	r.moves(shop, "a", "b")
	r.ends()
	r.scan()
	found := r.found()
	require.Len(t, found, 2)
	assert.Contains(t, found[0], "***")
	assert.Contains(t, found[1], "***")
	// The id keeps both in the store: TestMongo_AFindingOfAnotherPlaceIsStoredToo.
	assert.NotEqual(t, r.findings()[0].PathID, r.findings()[1].PathID)
}

func TestScan_SwitchedOffAndOnMeanwhile(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	last := &model.Result{StartedAt: r.now}
	before, again := r.on("a", "x"), r.on("a", "x")
	before.Last, again.Last = last, last
	again.Offs, again.Version = 1, 3
	r.step(before)
	r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() { r.holds(again) })
	r.lists(shop, "a", "b", "b")
	r.takesFindings()
	r.store.EXPECT().Move(alice, r.id, 0, shop, sha("a"), sha("b")).Return(secscan.ErrMoved).Once()
	r.refuses()
	assert.Zero(t, r.scan().Offs, "it began before it was turned off")
	assert.Zero(t, r.told)
	assert.True(t, again.Due(r.now), "a new one starts")
}
