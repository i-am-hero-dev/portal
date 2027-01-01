package automerge

import (
	"context"
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// setupLog is the log of a build that ended before the tests at step.
func setupLog(step string) string {
	return "2026-12-01T11:59:00.1Z The run ended before the tests, at this step: " + step + ".\n" +
		"2026-12-01T11:59:00.2Z ##[error]Process completed with exit code 1.\n"
}

// setupWorld is a pull request with an ok whose build, started by the label, broke at step.
func setupWorld(t *testing.T, step string) *world {
	t.Helper()
	w, _ := cutCIWorld(t)
	w.gh.repo.logs[100] = setupLog(step)
	return w
}

const (
	atLogin    = "login of the test users (hub.log)"
	compileLog = "2026-12-01T11:59:00.1Z ##[error]internal/a/a.go:3:2: undefined: x\n"
	specLog    = "2026-12-01T11:59:00.1Z Running 1 test using 1 worker\n2026-12-01T11:59:00.2Z   1 failed\n2026-12-01T11:59:00.3Z     tests/a.spec.ts:9:5 › a test\n"
)

func TestSetup_BuildsAgainOnce(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.reserves("+a")

	assert.Equal(t, ActionWait, w.run(t).Action)

	w.onceByLabel(t, "")
	w.noBack(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "ended before the tests, at this step: "+atLogin)
	assert.Contains(t, w.tasks.comments[0], "Log: ")
}

// The names must be those that the script prints, and its compile steps must not count.
func TestSetup_TheStepsOfTheScript(t *testing.T) {
	script, err := os.ReadFile("../../scripts/browser-tests.sh")
	require.NoError(t, err)
	var named []string
	for _, m := range regexp.MustCompile(`(?m)^step="([^"]+)"`).FindAllStringSubmatch(string(script), -1) {
		named = append(named, stepName(m[1]))
	}
	listed := append(append([]string{"make css", "go build"}, stepsOutside...), stepsOfChange...)
	assert.ElementsMatch(t, listed, named)
	assert.False(t, setupStep("make css"))
	assert.False(t, setupStep("go build"))
}

func TestSetup_ARedThatIsNotTheSetup(t *testing.T) {
	for name, log := range map[string]string{
		"a failed test beside the line": failedLog + setupLog(atLogin),
		"a failed spec beside the line": specLog + setupLog(atLogin),
		"a compile error before it":     compileLog + setupLog(atLogin),
		"make css":                      setupLog("make css"),
		"go build":                      setupLog("go build"),
		"an unknown step":               setupLog("something new"),
		"no line":                       "2026-12-01T11:59:00.2Z ##[error]Process completed with exit code 1.\n",
	} {
		w := setupWorld(t, atLogin)
		w.gh.repo.logs[100] = log

		assert.Equal(t, ActionFail, w.run(t).Action, name)
		w.nothingStarted(t, name)
	}
}

func TestSetup_TwiceOutsideTheChange(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.reserves("+a", "-a", "+b")
	w.run(t)
	w.newRun(150, "completed", "failure", setupLog("start of the containers"))

	assert.Equal(t, ActionBlock, w.run(t).Action)

	w.onceByLabel(t, "")
	w.noBack(t)
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "test setup broke twice at start of the containers")
}

func TestSetup_TwiceWhereTheChangeCan(t *testing.T) {
	w := setupWorld(t, "MongoDB answers (mongo.log)")
	w.reserves("+a", "-a", "+b")
	w.run(t)
	w.newRun(150, "completed", "failure", setupLog("the hub starts (hub.log)"))

	assert.Equal(t, ActionFail, w.run(t).Action)

	w.onceByLabel(t, "")
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	said := w.tasks.comments[len(w.tasks.comments)-1]
	assert.Contains(t, said, "test setup broke twice at the hub starts (hub.log)")
	assert.Contains(t, said, "hub.log of the run tells")
}

func TestSetup_OneAllowanceForBoth(t *testing.T) {
	t.Run("cut off, then the setup", func(t *testing.T) {
		w, _ := cutCIWorld(t)
		w.reserves("+a", "-a", "+b")
		w.run(t)
		w.newRun(150, "completed", "failure", setupLog(atLogin))
		assert.Equal(t, ActionFail, w.run(t).Action)
		w.onceByLabel(t, "")
		assert.Contains(t, w.tasks.comments[len(w.tasks.comments)-1], "after the first was cut off")
	})
	t.Run("the setup, then cut off", func(t *testing.T) {
		w := setupWorld(t, atLogin)
		w.reserves("+a", "-a", "+b")
		w.run(t)
		w.newRun(150, "completed", "failure", limitLog)
		assert.Equal(t, ActionBlock, w.run(t).Action)
		w.onceByLabel(t, "")
		w.noBack(t)
		require.Len(t, w.tasks.blockers, 1)
		assert.Contains(t, w.tasks.blockers[0], "after the test setup broke in the first")
	})
}

func TestSetup_APersonRanItAgain(t *testing.T) {
	w := setupWorld(t, "seed (seed.log)")
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 2, Event: "pull_request", Status: "completed", Conclusion: "failure"}

	assert.Equal(t, ActionFail, w.run(t).Action)

	w.nothingStarted(t, "")
}

func TestSetup_GreenSecondRun(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.reserves("+a", "-a")
	w.run(t)
	w.newRun(150, "completed", "success", "")

	assert.Equal(t, ActionMerge, w.run(t).Action)
}

func TestSetup_OneRedSeenTwice(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.reserves("+a", "-a")

	w.run(t)
	w.run(t)

	w.onceByLabel(t, "")
	assert.Len(t, w.tasks.comments, 1)
}

func TestSetup_HeadMovesBetweenOffAndOn(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.gh.repo.unlabelling = func() { w.push(sha2) }

	assert.Equal(t, ActionWait, w.run(t).Action)

	assert.Empty(t, w.gh.repo.labelled)
}

func TestSetup_TheAnswerIsLost(t *testing.T) {
	w := setupWorld(t, atLogin)
	now := w.clock()
	w.gh.repo.labelFail = errors.New("no answer")
	w.run(t)
	*now = now.Add(model.CIAskAgain)

	assert.Equal(t, ActionBlock, w.run(t).Action)

	w.onceByLabel(t, "")
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "its second run did not start")
}

func TestSetup_TheLogIsNotThere(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.gh.repo.logErr = ErrLogMissing

	assert.Equal(t, ActionWait, w.run(t).Action)

	w.nothingStarted(t, "")
	w.noBack(t)
	assert.Empty(t, w.tasks.comments)
}

func TestSetup_TheOKIsWithdrawnBetweenOffAndOn(t *testing.T) {
	w := setupWorld(t, atLogin)
	rv := &movingReviews{}
	w.act.Reviews = rv
	w.gh.repo.unlabelling = func() { rv.version, rv.hold = "2", reaction.Hold{Why: "said back", Settled: true} }

	w.run(t)

	assert.Empty(t, w.gh.repo.labelled)
	assert.Empty(t, w.recs.rec.Reruns)
}

// The pull request of the task that caused this: it was sent back before iamhero knew this.
func TestSetup_AHeadThatWasSentBackBefore(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.tasks.task.Status = taskmodel.StatusInProgress
	w.recs.rec.AutoMerges = []model.AutoMerge{{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeCheckFailed, Reason: "check build failure"}}

	assert.Equal(t, ActionWait, w.run(t).Action)

	w.onceByLabel(t, "")
}

func TestSetup_TwoLooksAtOnce(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.gh.repo.unlabelling = func() { assert.Equal(t, rerunWait, w.run(t).Reason) }

	assert.Equal(t, rerunPutWait, w.run(t).Reason)

	w.onceByLabel(t, "")
}

// The worker stops after the label is taken off and before it is put back.
func TestSetup_TheWorkerStopsBetweenOffAndOn(t *testing.T) {
	w := setupWorld(t, atLogin)
	now := w.clock()
	w.gh.repo.unlabelling = func() { panic("the worker stops") }
	assert.Panics(t, func() { _, _ = w.act.Run(context.Background(), w.in) })
	w.gh.repo.pr.Labels = nil
	*now = now.Add(model.CIAskAgain)

	assert.Equal(t, ActionBlock, w.run(t).Action)

	assert.Empty(t, w.gh.repo.labelled, "the label is never put on by guess")
	require.Len(t, w.tasks.blockers, 1)
}
