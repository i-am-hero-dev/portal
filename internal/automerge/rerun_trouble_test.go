package automerge

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestRerun_ACommentThatFailed(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "ra", "+a")
	w.tasks.failNext = 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	w.gh.repo.checks[1] = w.job(200, "build", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	require.Len(t, w.tasks.comments, 2)
	assert.Contains(t, w.tasks.comments[0], "runs once more")
	assert.Len(t, w.gh.repo.reran, 1)
}

func TestRerun_BackToAnEarlierHead(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "+b", "-a")
	w.run(t)
	w.push(sha2)
	w.gh.repo.checks[1] = w.job(150, "build", "failure", limitLog)
	w.run(t)
	assert.Equal(t, []int64{100, 150}, w.gh.repo.reran, "each head has one")
	w.push(sha1)
	w.gh.repo.checks[1] = w.job(200, "build", "failure", limitLog)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Len(t, w.gh.repo.reran, 2)
}

func TestRerun_OnlyWithTheOK(t *testing.T) {
	w, _ := cutWorld(t)
	reviews := w.act.Reviews
	w.act.Reviews = &fakeReviews{reaction.Hold{Why: "not reviewed"}}
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.reran)
	w.noBack(t)
	w.act.Reviews = reviews
	w.run(t)
	assert.Equal(t, []int64{100}, w.gh.repo.reran)
}

// A push that comes after the look has judged starts nothing, and uses up nothing.
func TestRerun_APushJustBefore(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.reading = func() { w.gh.repo.reading = func() { w.gh.repo.pr.HeadSHA = sha2 } }
	assert.Equal(t, ciLookWait, w.run(t).Reason)
	assert.Empty(t, w.gh.repo.reran)
	assert.Empty(t, w.recs.rec.Reruns)
}

func TestRerun_Refused(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.rerunDown = ErrRerunRefused
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Len(t, w.tasks.blockers, 1)
	w.noBack(t)
}

func TestRerun_TheRunIsNotOver(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.rerunDown = ErrRerunNotAsked
	assert.Equal(t, rerunBusy, w.run(t).Reason)
	assert.Empty(t, w.recs.rec.Reruns, "nothing was asked for")
	w.gh.repo.rerunDown = nil
	w.run(t)
	assert.Len(t, w.gh.repo.reran, 1)

	w, _ = cutWorld(t)
	w.gh.repo.rerunDown, w.in.LastTry = ErrRerunNotAsked, true
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Len(t, w.tasks.blockers, 1)
}

func TestRerun_TheLogIsNotThereYet(t *testing.T) {
	for _, conclusion := range []string{"failure", "cancelled"} {
		w, now := cutWorld(t)
		w.gh.repo.checks[1] = w.job(100, "build", conclusion, "")
		w.gh.repo.logErr = ErrLogMissing
		ended := w.gh.repo.checks[1].CompletedAt
		*now = ended.Add(logGrace - time.Millisecond)
		if conclusion == "failure" {
			assert.Equal(t, logWait, w.run(t).Reason)
		}
		*now = ended.Add(logGrace)
		want := map[string]string{"failure": logWait, "cancelled": rerunPutWait}[conclusion]
		assert.Equal(t, want, w.run(t).Reason, conclusion)
		w.noBack(t)
	}
	w, _ := cutWorld(t)
	w.gh.repo.logErr = errors.New("502")
	assert.Equal(t, logWait, w.run(t).Reason)
	w.noBack(t)
	w.gh.repo.checks = append(w.gh.repo.checks, ciCheck("lint", "startup_failure"))
	assert.Equal(t, ActionFail, w.run(t).Action, "another check is red for sure")
}

// No event says that no second run comes: the workflow looks until the task is told.
func TestRerun_NoRunComes(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves(append([]string{"+a"}, slices.Repeat([]string{"-a"}, 13)...)...)
	w.runWorkflow(t)
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "did not start")
	w.noBack(t)
}

func TestCutWords(t *testing.T) {
	for words, want := range map[string]bool{
		"The action 'Tests' has timed out after 20 minutes.":                                             true,
		"The job running on runner box-1 has exceeded the maximum execution time of 30 minutes.":         true,
		"The job has exceeded the maximum execution time of 30m0s":                                       true,
		"The operation was canceled.":                                                                    true,
		"The runner has received a shutdown signal. This can happen when the runner service is stopped.": true,
		"":                                       false,
		"The action 'Tests' has timed out after": false,
		"panic: test timed out after 10m0s":      false,
		"it said: The operation was canceled.":   false,
		"The operation was canceled. by a test":  false,
	} {
		assert.Equal(t, want, cutWords.MatchString(words), words)
	}
}

// A head that got its back before iamhero knew better: the next look, which open_pr asks
// for too, starts the second run.
func TestRerun_AHeadThatWasSentBackBefore(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "-a")
	w.tasks.task.Status = taskmodel.StatusInProgress
	w.recs.rec.AutoMerges = []model.AutoMerge{{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeCheckFailed, Reason: "check build failure"}}
	w.run(t)
	assert.Equal(t, []int64{100}, w.gh.repo.reran)
	w.gh.repo.checks[1] = w.job(200, "build", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusReview}, w.tasks.moves)
}

// GitHub never gives the log: the task is told, and not sent back for what nobody knows.
func TestRerun_TheLogStaysUnreadable(t *testing.T) {
	for _, err := range []error{errors.New("502"), ErrLogMissing} {
		w, _ := cutWorld(t)
		w.gh.repo.logErr = err
		w.runWorkflow(t)
		require.Len(t, w.tasks.blockers, 1)
		assert.Contains(t, w.tasks.blockers[0], "its log cannot be read")
		assert.Contains(t, w.tasks.blockers[0], w.gh.repo.checks[1].URL)
		assert.Empty(t, w.gh.repo.reran)
		w.noBack(t)
	}
}

func TestRerun_TheLogComesLate(t *testing.T) {
	for log, want := range map[string]Action{limitLog: ActionWait, failedLog: ActionFail} {
		w, now := cutWorld(t)
		w.reserves("+a", "-a")
		w.gh.repo.checks[1] = w.job(100, "build", "failure", log)
		w.gh.repo.logErr = ErrLogMissing
		*now = w.gh.repo.checks[1].CompletedAt.Add(logGrace)
		assert.Equal(t, logWait, w.run(t).Reason)
		w.noBack(t)
		w.gh.repo.logErr = nil
		assert.Equal(t, want, w.run(t).Action)
		w.run(t)
		if want == ActionFail {
			assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
			assert.Empty(t, w.gh.repo.reran)
			continue
		}
		assert.Equal(t, []int64{100}, w.gh.repo.reran)
		w.noBack(t)
	}
}

// Two workflows have a check of the same name: what one of them did says nothing of the other.
func TestRerun_TwoChecksOfOneName(t *testing.T) {
	w, now := cutWorld(t)
	w.reserves("+a", "-a")
	w.gh.repo.checks[1].Suite = 1
	other := w.job(101, "build", "success", "")
	other.Suite = 2
	w.gh.repo.checks = append(w.gh.repo.checks, other)
	w.gh.repo.rerunDown = ErrRerunRefused
	for range 3 {
		w.run(t)
		*now = now.Add(model.CIStartGrace)
	}
	assert.Empty(t, w.gh.repo.merges, "the first one never passed")

	w, _ = cutWorld(t)
	w.reserves("+a", "-a")
	w.gh.repo.checks[1].Suite = 1
	other = w.job(101, "build", "failure", limitLog)
	other.Suite = 2
	w.gh.repo.checks = append(w.gh.repo.checks, other)
	w.run(t)
	w.run(t)
	assert.Equal(t, []int64{100, 101}, w.gh.repo.reran, "each has its own second run")
	assert.Empty(t, w.tasks.blockers)
}

// Another job of the workflow ran again, so GitHub lists the one that was cut off anew.
func TestRerun_ListedAnewIsNoSecondRun(t *testing.T) {
	w, now := cutWorld(t)
	began := now.Add(-time.Hour)
	w.gh.repo.checks[1].StartedAt = began
	w.gh.repo.rerunDown = errors.New("502")
	w.run(t)
	copied := w.job(150, "build", "failure", limitLog)
	copied.StartedAt = began
	w.gh.repo.checks = append(w.gh.repo.checks, copied)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	assert.Empty(t, w.tasks.comments, "nobody knows of a second run")
}

func TestRerun_TheRecordOfTheAnswerFails(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.rerunning = func() { w.recs.failsNext() }
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.gh.repo.checks[1] = w.job(200, "build", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Len(t, w.gh.repo.reran, 1)
	assert.Contains(t, w.tasks.comments[0], "runs once more")
}

// The type of the error has the workflow report a pull request that cannot be read.
func TestRerun_GitHubFailsBeforeTheCall(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.reading = func() { w.gh.repo.reading = func() { w.gh.repo.prErr = errors.New("502") } }
	_, err := w.act.Run(context.Background(), w.in)
	require.True(t, IsUnreadable(err))
	assert.Empty(t, w.recs.rec.Reruns)
}
