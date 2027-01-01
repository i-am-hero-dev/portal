//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The clean-up reads a file of the attempt that never answers: a pipe nobody writes to. The
// hub hears each heartbeat, and gives this machine no other job of the kind.
func TestTestJobs_ACleanUpThatHangs(t *testing.T) {
	// Jobs of their own: the end of a job stops whatever carries its id, also in another test.
	for name, c := range map[string]struct {
		job, next   string
		runnerStops bool
		askedBefore bool // the runner asks for the next job before this one hangs, and gets it after
	}{
		"it ends later":                     {job: "1", next: "2"},
		"the runner stops":                  {job: "3", next: "4", runnerStops: true},
		"the next one was asked for before": {job: "e", next: "f", askedBefore: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			origin, checkout := github(t)
			sha := commitFile(t, origin, "a.txt", "a", "a")
			note := "../../" + dockerNote
			h := trainOf(testJob(c.job, "unit", sha, "rm -f "+note+"; mkfifo "+note), testJob(c.next, "unit", sha, "true"))
			h.again = map[string]*proto.TestJob{}
			if c.askedBefore {
				h.asks = func() {
					h.mu.Lock()
					hangs := h.busy[jobID(c.job)] != ""
					h.mu.Unlock()
					for hangs && h.result(jobID(c.job)) == nil && t.Context().Err() == nil {
						time.Sleep(time.Millisecond)
					}
				}
			}
			l := trainLoop(t, h, checkout)
			l.testTimes.end, l.testTimes.again = 8*time.Second, 100*time.Millisecond
			said := make(chan string, 1) // what a hello says when the hub frees the lane
			h.lost = func(string) bool {
				if h.busy[jobID(c.job)] != "" && l.testsStuck.Load() > 0 {
					select {
					case said <- l.testsHeld():
					default:
					}
				}
				return false
			}
			root := filepath.Join(l.Cfg.DataDir, testsDir, jobID(c.job)+"-1")
			release := func() {
				pipe := filepath.Join(root, dockerNote)
				if w, err := os.OpenFile(pipe, os.O_RDWR, 0); err == nil { // the reader goes on
					assert.NoError(t, os.Remove(pipe))
					assert.NoError(t, w.Close())
				}
			}
			stop := runTrain(t, l)
			waitUntil(t, func() bool { return h.result(jobID(c.job)) != nil }, "it is given up")
			res := h.result(jobID(c.job))
			assert.Equal(t, proto.TestBroken, res.State)
			assert.Contains(t, res.Reason, "does not come to an end")
			require.Len(t, said, 1, "before the hub gives out the next one")
			assert.Equal(t, model.HeldByJob, <-said)
			backs := func() int {
				h.mu.Lock()
				defer h.mu.Unlock()
				return h.backs
			}
			if c.askedBefore { // while this one still hangs
				waitUntil(t, func() bool { return backs() == 1 }, "the next one is given back")
			}
			time.Sleep(200 * time.Millisecond)
			assert.Equal(t, model.HeldByJob, l.testsHeld())
			assert.Nil(t, h.result(jobID(c.next)), "it waits")
			assert.True(t, exists(root)())
			if c.runnerStops {
				left, done := countdown(20 * time.Second)
				stop()
				assert.Positive(t, left(), "it stops in time")
				done()

				next := trainLoop(t, trainOf(), checkout) // the next runner hangs at the same place
				next.Cfg.DataDir = l.Cfg.DataDir
				stop = runTrain(t, next)
				waitUntil(t, func() bool { return next.testsHeld() == model.HeldByJob }, "it says so")
				time.Sleep(2 * time.Second)
				assert.Equal(t, model.HeldByJob, next.testsHeld())
				left, done = countdown(20 * time.Second)
				stop()
				assert.Positive(t, left(), "it stops in time")
				done()
				release()
				return
			}
			release()
			waitUntil(t, func() bool { return !exists(root)() }, "cleaned up")
			waitUntil(t, func() bool { return h.result(jobID(c.next)) != nil }, "the next one runs")
			assert.Equal(t, proto.TestPassed, h.result(jobID(c.next)).State, h.result(jobID(c.next)).Reason)
			assert.Empty(t, l.testsHeld())
			if c.askedBefore {
				assert.Equal(t, 1, backs(), "it was given back once")
			}
		})
	}
}
