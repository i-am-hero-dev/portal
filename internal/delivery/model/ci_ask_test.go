package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAskCI_OnePerPullRequest(t *testing.T) {
	d, now, lease := &Delivery{}, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), bson.NewObjectID()
	require.NoError(t, d.LockCI("a/b", 1, lease, now, now.Add(time.Minute)))
	require.NoError(t, d.LockCI("a/b", 12, lease, now, now.Add(time.Minute)))
	require.NoError(t, d.AskCI("a/b", 1, "x", false, lease, now))
	require.NoError(t, d.AskCI("a/b", 12, "x", false, lease, now))
	require.NoError(t, d.AskCI("A/b", 1, "y", false, lease, now))
	require.Len(t, d.CIAsks, 2)
	assert.Equal(t, "y", d.CIAskOf("a/B", 1).SHA)
	assert.Nil(t, d.CIAskOf("a/bc", 1))
	assert.Nil(t, d.CIAskOf("a/b", 2))
}

func TestLockCI(t *testing.T) {
	d, now := &Delivery{}, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	first, second := bson.NewObjectID(), bson.NewObjectID()
	ends := now.Add(time.Minute)
	require.NoError(t, d.LockCI("a/b", 1, first, now, ends))
	assert.Nil(t, d.CIAskOf("a/b", 1), "a lease asks for nothing")
	assert.Error(t, d.LockCI("A/b", 1, second, ends.Add(-time.Millisecond), ends))
	assert.NoError(t, d.LockCI("a/b", 12, second, now, ends), "another pull request")
	require.NoError(t, d.AskCI("a/b", 1, "x", false, first, now))
	assert.Error(t, d.LockCI("a/b", 1, second, now, ends), "the ask keeps the lease")

	require.NoError(t, d.LockCI("a/b", 1, second, ends, ends.Add(time.Minute)), "the holder died")
	assert.Error(t, d.UnlockCI("a/b", 1, first), "it is not the holder any more")
	assert.NoError(t, d.UnlockCI("a/b", 1, second))
	assert.Equal(t, "x", d.CIAskOf("a/b", 1).SHA)
	assert.NoError(t, d.LockCI("a/b", 1, first, now, ends))
}

func TestSetCheck_ASkippedRunReplacesNothing(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	red := PRCheck{Name: "build", Conclusion: "failure", At: at}
	skipped := PRCheck{Name: "build", Conclusion: "skipped", At: at.Add(time.Minute)}
	p := &PR{}
	assert.True(t, p.SetCheck(red))
	assert.False(t, p.SetCheck(skipped))
	assert.Equal(t, []PRCheck{red}, p.Checks)

	p = &PR{}
	assert.True(t, p.SetCheck(skipped))
	assert.True(t, p.SetCheck(red), "its event came later")
	assert.Equal(t, []PRCheck{red}, p.Checks)
	green := PRCheck{Name: "build", Conclusion: "success", At: at.Add(time.Second)}
	assert.True(t, p.SetCheck(green))
	assert.False(t, p.SetCheck(red))
}
