package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ciRun(n int64, started time.Time, passed bool) *CIResult {
	return &CIResult{RunID: n, Check: "build", Passed: passed, StartedAt: started, EndedAt: started.Add(7 * time.Minute)}
}

func withOpenPull() *Delivery {
	return &Delivery{TaskKey: "DEMO-1", PRs: []PR{{Repo: "Acme/App", Number: 7, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: "a", At: ago(time.Hour)}}}
}

func move(t *testing.T, d *Delivery, before, head, state string, at time.Time) {
	t.Helper()
	pr := &PR{Repo: repo, Number: 7, State: state, Branch: "hero/DEMO-1", HeadSHA: head, At: at}
	require.True(t, d.FollowPR(pr, &HeadEvent{Repo: repo, Before: before, Head: head, At: at}))
}

func TestTakeCI_TheHeadMoved(t *testing.T) {
	d := withOpenPull()
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, true)))
	move(t, d, "a", "b", PROpen, noon)
	assert.Nil(t, d.PRs[0].CI, "nothing of a on b")
	require.ErrorIs(t, d.TakeCI(repo, 7, "a", ciRun(2, noon, false)), ErrOvertaken)
	require.ErrorIs(t, d.TakeCI(repo, 7, "", ciRun(2, noon, false)), ErrOvertaken)
	require.ErrorIs(t, d.TakeCI(repo, 8, "b", ciRun(2, noon, false)), ErrOvertaken)
	assert.Nil(t, d.PRs[0].CI)
}

func TestTakeCI_TheLaterStartCounts(t *testing.T) {
	red, green := ciRun(1, noon, false), ciRun(2, noon.Add(time.Minute), true)
	red.EndedAt = green.EndedAt.Add(time.Hour) // it ended last
	for name, order := range map[string][]*CIResult{"in order": {red, green}, "the other way round": {green, red}} {
		d := withOpenPull()
		require.NoError(t, d.TakeCI(repo, 7, "a", order[0]), name)
		if err := d.TakeCI(repo, 7, "a", order[1]); err != nil {
			require.ErrorIs(t, err, ErrOvertaken, name)
		}
		assert.True(t, d.PRs[0].CI.Passed, name)
	}
	// Both started in the same second: the higher id.
	d := withOpenPull()
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(9, noon, true)))
	require.ErrorIs(t, d.TakeCI(repo, 7, "a", ciRun(8, noon, false)), ErrOvertaken)
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(10, noon, false)))
	assert.False(t, d.PRs[0].CI.Passed)
}

func TestTakeCI_AfterTheMerge(t *testing.T) {
	merged := func(d *Delivery) {
		require.True(t, d.MergePR(&PR{Repo: repo, Number: 7, State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: "a", MergeSHA: "m", At: noon}))
	}
	d := withOpenPull()
	merged(d)
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, true)), "read before the merge, stored after it")
	assert.True(t, d.PRs[0].CI.Passed)

	d = withOpenPull()
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, true)))
	merged(d)
	require.Equal(t, PRMerged, d.PRs[0].State)
	assert.NotNil(t, d.PRs[0].CI, "it stays with the merged one")
}

func TestTakeCI_BackToTheSameHead(t *testing.T) {
	d := withOpenPull()
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, true)))
	move(t, d, "a", "b", PROpen, noon)
	move(t, d, "b", "a", PROpen, noon.Add(time.Minute))
	require.Equal(t, "a", d.PRs[0].HeadSHA)
	assert.Nil(t, d.PRs[0].CI)
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, true)), "a run from before is of the same commit")
}

func TestTakeCI_Twice(t *testing.T) {
	d := withOpenPull()
	require.NoError(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, false)))
	require.ErrorIs(t, d.TakeCI(repo, 7, "a", ciRun(1, noon, false)), ErrUnchanged)
	more := ciRun(1, noon, false)
	more.Failed = "TestExport"
	require.NoError(t, d.TakeCI(repo, 7, "a", more), "GitHub listed what the run says later")
	more.Failed = "changed by the caller"
	assert.Equal(t, "TestExport", d.PRs[0].CI.Failed)
}
