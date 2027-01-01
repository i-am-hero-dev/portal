//go:build night

package runnercli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// A runner that stops gives its job back.
func TestTestJobs_AStoppedRunnerGivesTheJobBack(t *testing.T) {
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	started := filepath.Join(t.TempDir(), "started")
	h := trainOf(testJob("1", "unit", sha, "touch "+started+"; sleep 60"))
	_, stop := train(t, h, checkout)
	waitUntil(t, exists(started), "the command runs")
	stop()
	require.NotNil(t, h.result(jobID("1")))
	assert.Equal(t, proto.TestWaiting, h.result(jobID("1")).State)
}

// The hub gave the job to another machine while its command ran.
func TestTestJobs_ALostJobIsStopped(t *testing.T) {
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	pid := filepath.Join(t.TempDir(), "pid")
	h := trainOf(testJob("1", "unit", sha, "echo $$ > "+pid+".new; mv "+pid+".new "+pid+"; sleep 60"))
	l, stop := train(t, h, checkout)
	waitUntil(t, exists(pid), "the command runs")
	dir := filepath.Join(l.Cfg.DataDir, testsDir, jobID("1")+"-1")
	require.True(t, exists(dir)())
	h.mu.Lock()
	h.lost = func(id string) bool { return id == jobID("1") }
	h.mu.Unlock()
	waitUntil(t, func() bool { return !exists(dir)() }, "stopped and removed")
	assert.False(t, alive(t, pid))
	stop()
	assert.Nil(t, h.result(jobID("1")))
}

// The reports of a machine do not get through but its questions do: the hub gives it
// the same job again. The first attempt is stopped before the second starts, and its
// end does not touch the folder of the second.
func TestTestJobs_AJobThatComesBackWaitsForItsEarlierTry(t *testing.T) {
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	dir := t.TempDir()
	pid, second := filepath.Join(dir, "pid"), filepath.Join(dir, "second")
	command := "if [ -e " + pid + " ]; then kill -0 $(cat " + pid + ") && exit 9; touch " + second + "; sleep 0.3; pwd; cat a.txt; " +
		"else echo $$ > " + pid + ".new; mv " + pid + ".new " + pid + "; sleep 60; fi"
	h := trainOf(testJob("1", "browser", sha, command))
	train(t, h, checkout)
	waitUntil(t, exists(pid), "the first attempt runs")
	h.mu.Lock()
	h.deaf = true
	delete(h.busy, jobID("1")) // the hub waited long enough
	again := testJob("1", "browser", sha, command)
	again.Lease = 2
	h.jobs = []*proto.TestJob{again}
	h.mu.Unlock()
	waitUntil(t, exists(second), "the second attempt runs")
	h.mu.Lock()
	h.deaf = false
	h.mu.Unlock()
	waitUntil(t, func() bool { return h.result(jobID("1")) != nil }, "a result")
	res := h.result(jobID("1"))
	assert.Equal(t, proto.TestPassed, res.State, res.Reason+res.Log)
	assert.Equal(t, int64(2), res.Lease)
	assert.Contains(t, res.Log, jobID("1")+"-2/", "each attempt has a folder of its own")
}

// Without news from the hub the command is stopped before the hub gives the job out.
func TestTestJobs_NoContactStopsTheCommand(t *testing.T) {
	t.Parallel()
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	pid := filepath.Join(t.TempDir(), "pid")
	h := trainOf(testJob("6", "browser", sha, "echo $$ > "+pid+".new; mv "+pid+".new "+pid+"; sleep 60"))
	l := trainLoop(t, h, checkout)
	l.testLease = 3 * time.Second
	stop := runTrain(t, l)
	waitUntil(t, exists(pid), "the command runs")
	h.mu.Lock()
	h.deaf = true
	h.mu.Unlock()
	waitUntil(t, func() bool { return !alive(t, pid) }, "stopped")
	stop()
	assert.Nil(t, h.result(jobID("6")), "the hub takes the job back by itself")
}
