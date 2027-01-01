//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// train starts the test lanes of a machine that has the repo; stop ends them.
func train(t *testing.T, h *trainHub, checkout string) (machine *Loop, stop func()) {
	t.Helper()
	l := trainLoop(t, h, checkout)
	return l, runTrain(t, l)
}

// The command sees the commit, not the checkout, and nothing is left behind.
func TestTestJobs_RunsTheCommitAndTellsTheResult(t *testing.T) {
	t.Setenv("HOME_BANK_KEY", "k-123")
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "from the commit", "a")
	commitFile(t, origin, "a.txt", "newer", "b")
	h := trainOf(
		testJob("1", "unit", sha, `cat a.txt; echo "key=[$HOME_BANK_KEY]"`),
		testJob("2", "browser", sha, "echo two tests failed; exit 3"),
		testJob("3", "integration", strings.Repeat("ab", 20), "true"),
	)
	l, stop := train(t, h, checkout)
	waitUntil(t, func() bool {
		return h.result(jobID("1")) != nil && h.result(jobID("2")) != nil && h.result(jobID("3")) != nil
	}, "three results")
	stop()
	ok, bad, none := h.result(jobID("1")), h.result(jobID("2")), h.result(jobID("3"))
	assert.Equal(t, proto.TestPassed, ok.State)
	assert.Equal(t, 0, *ok.ExitCode)
	assert.Contains(t, ok.Log, "from the commit")
	assert.Contains(t, ok.Log, "key=[]", "the runner's own environment stays out")
	assert.Equal(t, proto.TestFailed, bad.State)
	assert.Equal(t, 3, *bad.ExitCode)
	assert.Contains(t, bad.Log, "two tests failed")
	assert.Equal(t, proto.TestBroken, none.State)
	assert.Contains(t, none.Reason, "could not prepare the commit")
	left, err := os.ReadDir(filepath.Join(l.Cfg.DataDir, testsDir))
	require.NoError(t, err)
	assert.Empty(t, left)
}

// Jobs of two kinds run at the same time while an agent run has the only place, and the
// next agent run starts while they run.
func TestTestJobs_TakeNoPlaceOfAnAgentRun(t *testing.T) {
	origin, checkout := github(t)
	sha := commitFile(t, origin, "a.txt", "a", "a")
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	open := func(name string) { require.NoError(t, os.WriteFile(at(name), nil, 0o600)) }
	hold := func(name, gate string) string {
		return "touch " + at(name) + "; while [ ! -e " + at(gate) + " ]; do sleep 0.02; done"
	}
	h := trainOf()
	h.runs = []*proto.Run{{ID: runA, TaskKey: "DEMO-1", Mode: model.ModeTest}, {ID: jobID("b"), TaskKey: "DEMO-2", Mode: model.ModeTest}}
	l, _ := train(t, h, checkout)
	require.Equal(t, 1, l.Cfg.MaxRuns)
	// The first agent run ends when its gate opens, the second when the other does.
	l.TestCommand = []string{"sh", "-c", "if [ ! -e " + at("agent1") + " ]; then " + hold("agent1", "gate1") + "; else " + hold("agent2", "gate2") + "; fi"}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- l.Leases(ctx) }()
	t.Cleanup(func() { open("gate1"); open("gate2"); open("gate"); cancel(); <-ended })
	waitUntil(t, exists(at("agent1")), "an agent run takes the only place")

	h.mu.Lock()
	h.jobs = []*proto.TestJob{testJob("1", "integration", sha, hold("integration", "gate")), testJob("2", "browser", sha, hold("browser", "gate")), testJob("3", "browser", sha, "true")}
	h.mu.Unlock()
	waitUntil(t, exists(at("integration")), "the command of one kind runs")
	waitUntil(t, exists(at("browser")), "the command of the other kind runs")
	assert.False(t, exists(at("agent2"))(), "the machine is still full")
	open("gate1")
	waitUntil(t, exists(at("agent2")), "the next agent run starts beside the tests")
	assert.Nil(t, h.result(jobID("1")))
	assert.Nil(t, h.result(jobID("2")))
	assert.Nil(t, h.result(jobID("3")), "it waits for the other browser job")
	open("gate")
	waitUntil(t, func() bool { return h.result(jobID("3")) != nil }, "the second browser job")
	assert.Equal(t, 2, h.most)
}

// trainLoop runs the commands of the jobs with the real program.
func trainLoop(t *testing.T, h *trainHub, checkout string) *Loop {
	t.Helper()
	l := jobLoop(t, h, checkout)
	l.testShell = builtCLI(t)
	return l
}

// exists says whether the file is there.
func exists(file string) func() bool {
	return func() bool { _, err := os.Stat(file); return err == nil }
}
