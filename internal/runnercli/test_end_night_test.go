//go:build night

package runnercli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// Every heartbeat gets through, and the job does not come to its end.
func TestTestJobs_NoRenewalWithoutEnd(t *testing.T) {
	t.Parallel()
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	pid := filepath.Join(t.TempDir(), "pid")
	h := trainOf(testJob("5", "unit", sha, "echo $$ > "+pid+".new; mv "+pid+".new "+pid+"; sleep 60"))
	l := trainLoop(t, h, checkout)
	l.testLease = 3 * time.Second
	l.testTimes.rest = 12*time.Second - time.Minute // the limit of its command is a minute
	require.Equal(t, 12*time.Second, l.longestTest(testJob("5", "unit", sha, "")))
	runTrain(t, l)
	root := filepath.Join(l.Cfg.DataDir, testsDir, jobID("5")+"-1")
	waitUntil(t, exists(pid), "the command runs")
	assert.Empty(t, l.testsHeld(), "it is only busy")
	waitUntil(t, func() bool { return l.testsHeld() == model.HeldByJob }, "it says that it hangs")
	waitUntil(t, func() bool { return !alive(t, pid) }, "stopped")
	waitUntil(t, func() bool { return !exists(root)() }, "cleaned up")
	waitUntil(t, func() bool { return l.testsHeld() == "" }, "the lane is free")
	assert.Nil(t, h.result(jobID("5")), "the hub takes the job back by itself")
	l.testTimes.rest = 0
	assert.Equal(t, time.Hour+time.Minute, l.longestTest(testJob("5", "unit", sha, "")))
}
