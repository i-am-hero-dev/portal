package runnercli

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
)

// A hub that has not heard yet that this machine takes test jobs answers at once.
func TestTestJobs_AskSlowlyWhenTheHubAnswersAtOnce(t *testing.T) {
	t.Parallel()
	h := trainOf()
	l := jobLoop(t, h, "")
	l.Beat = 200 * time.Millisecond
	stop := runTrain(t, l)
	time.Sleep(time.Second)
	stop()
	assert.LessOrEqual(t, h.asked, 6)
	assert.GreaterOrEqual(t, h.asked, 2)
}

// The disk filled up while the hub waited for a job.
func TestTestJobs_AJobIsGivenBackWhenTheDiskIsFullByThen(t *testing.T) {
	h := trainOf(testJob("1", "unit", strings.Repeat("ab", 20), "true"))
	l := jobLoop(t, h, "")
	l.Doctor.FreeGB = func(string) (float64, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.asked > 0 {
			return 0, nil
		}
		return 100, nil
	}
	runTrain(t, l)
	waitUntil(t, func() bool { return h.result(jobID("1")) != nil }, "given back")
	assert.Equal(t, proto.TestWaiting, h.result(jobID("1")).State)
}
