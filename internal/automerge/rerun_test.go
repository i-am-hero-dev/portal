package automerge

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
)

const (
	limitLog  = "2026-12-01T11:59:00.1Z ok  \tacme/a\t1s\n2026-12-01T11:59:00.2Z ##[error]The action 'Tests' has timed out after 20 minutes.\n"
	failedLog = "2026-12-01T11:59:00.1Z --- FAIL: TestSum (0.01s)\n2026-12-01T11:59:00.1Z     sum_test.go:9: got 3\n2026-12-01T11:59:00.1Z FAIL\tacme/b\t1s\n"
	lintLog   = "2026-12-01T11:59:00.1Z ##[error]the file is not formatted\n"
)

func (f *fakeTasks) Blocker(ctx context.Context, id bson.ObjectID, body string) error {
	err := f.Comment(ctx, id, body)
	if err == nil {
		f.blockers = append(f.blockers, body)
	}
	return err
}

func (r *fakeRepo) JobLog(_ context.Context, job int64) (io.ReadCloser, error) {
	if r.logErr != nil {
		return nil, r.logErr
	}
	return io.NopCloser(strings.NewReader(r.logs[job])), nil
}

func (r *fakeRepo) RerunJob(_ context.Context, job int64) error {
	runHook(&r.rerunning)
	if r.rerunDown != nil {
		return r.rerunDown
	}
	r.reran = append(r.reran, job)
	return r.rerunLost
}

// job is a finished check of GitHub Actions with its log.
func (w *world) job(id int64, name, conclusion, log string) Check {
	c := ciCheck(name, conclusion)
	c.ID, c.URL, c.CompletedAt = id, "https://github.com/alice/portal/job/1", time.Date(2026, 12, 1, 11, 59, 0, 0, time.UTC)
	if w.gh.repo.logs == nil {
		w.gh.repo.logs = map[int64]string{}
	}
	w.gh.repo.logs[id] = log
	return c
}

// cutWorld is a pull request with an ok whose check build, which every push starts, hit
// its limit.
func cutWorld(t *testing.T) (w *world, now *time.Time) {
	t.Helper()
	w = labelWorld(t)
	w.gh.repo.rules.CI = prpolicy.CI{}
	now = w.clock()
	w.gh.repo.checks = append(w.gh.repo.checks, w.job(100, "build", "failure", limitLog))
	return w, now
}

func (w *world) noBack(t *testing.T) {
	t.Helper()
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, taskmodel.StatusReview, w.tasks.task.Status)
}

func TestRerun_ATimeoutIsNoBack(t *testing.T) {
	for name, tc := range map[string]struct{ conclusion, log string }{
		"a step hit its limit":  {"failure", limitLog},
		"the job hit its limit": {"cancelled", "2026-12-01T11:59:00.1Z ##[error]The operation was canceled.\n"},
		"GitHub says so itself": {"timed_out", ""},
	} {
		w, _ := cutWorld(t)
		w.reserves("+a", "-a")
		w.gh.repo.checks[1] = w.job(100, "build", tc.conclusion, tc.log)
		assert.Equal(t, Result{Action: ActionWait, Reason: rerunPutWait}, w.run(t), name)
		assert.Equal(t, ActionWait, w.run(t).Action, name)
		assert.Equal(t, []int64{100}, w.gh.repo.reran, name)
		w.noBack(t)
		require.Len(t, w.tasks.comments, 1, name)
		assert.Contains(t, w.tasks.comments[0], "runs once more", name)
		assert.Empty(t, w.tasks.blockers, name)
	}
}

func TestRerun_ARealFailureIsABack(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(w *world)
		check  string
	}{
		"a failed test":               {func(w *world) { w.gh.repo.logs[100] = failedLog }, "build"},
		"a failed test, then a limit": {func(w *world) { w.gh.repo.logs[100] = failedLog + limitLog }, "build"},
		"another error of the job":    {func(w *world) { w.gh.repo.logs[100] = lintLog }, "build"},
		"another error and a limit":   {func(w *world) { w.gh.repo.logs[100] = lintLog + limitLog }, "build"},
		"nothing in the log":          {func(w *world) { w.gh.repo.logs[100] = "" }, "build"},
		"no log for the App":          {func(w *world) { w.gh.repo.logErr = ErrNoLog }, "build"},
		"another check is red": {func(w *world) {
			w.gh.repo.checks = append(w.gh.repo.checks, w.job(101, "lint", "failure", lintLog))
		}, "lint"},
		"a check of another app": {func(w *world) { w.act.CIApps = []int64{999}; w.gh.repo.checks[1].AppID = 999 }, "build"},
	} {
		w, _ := cutWorld(t)
		tc.change(w)
		res := w.run(t)
		assert.Equal(t, ActionFail, res.Action, name)
		assert.Contains(t, res.Reason, "check "+tc.check, name)
		assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves, name)
		assert.Empty(t, w.gh.repo.reran, name)
	}
}

func TestRerun_TheSecondOneIsABlocker(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "-a", "+b", "-a", "-b")
	w.run(t)
	w.gh.repo.checks[1] = w.job(200, "build", "failure", limitLog)
	for range 2 {
		assert.Equal(t, ActionBlock, w.run(t).Action)
	}
	assert.Len(t, w.gh.repo.reran, 1)
	w.noBack(t)
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "https://github.com/alice/portal/job/1")
}

func TestRerun_TheSecondRunIsJudged(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.gh.repo.checks[1] = w.job(200, "build", "failure", failedLog)
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)

	w, _ = cutWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.gh.repo.checks[1] = w.job(200, "build", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

func TestRerun_TheOldRunIsStillListed(t *testing.T) {
	w, _ := cutWorld(t)
	w.reserves("+a", "-a", "-a")
	w.run(t)
	second := w.job(200, "build", "", "")
	second.Status = "in_progress"
	w.gh.repo.checks = append(w.gh.repo.checks, second)
	assert.Equal(t, ActionWait, w.run(t).Action)
	w.gh.repo.checks[2] = w.job(200, "build", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

func TestRerun_TwoLooksAtOnce(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.rerunning = func() { assert.Equal(t, rerunWait, w.run(t).Reason) }
	w.run(t)
	assert.Equal(t, []int64{100}, w.gh.repo.reran)

	w, _ = cutWorld(t)
	other := false
	w.gh.repo.reading = func() { // both have read the record before either wrote
		w.gh.repo.reading = func() {
			if !other {
				other = true
				w.run(t)
			}
		}
	}
	w.run(t)
	assert.Equal(t, []int64{100}, w.gh.repo.reran)
}

func TestRerun_LostAnswer(t *testing.T) {
	w, _ := cutWorld(t)
	w.gh.repo.rerunLost = errors.New("no answer")
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Empty(t, w.tasks.comments, "nobody knows yet")
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.gh.repo.checks[1] = w.job(200, "build", "failure", limitLog)
	assert.Equal(t, ActionBlock, w.run(t).Action, "it was the second run")
	assert.Equal(t, []int64{100}, w.gh.repo.reran)
	require.Len(t, w.tasks.comments, 2)
	assert.Contains(t, w.tasks.comments[0], "runs once more")
	assert.Len(t, w.tasks.blockers, 1)
}

func TestRerun_StoppedBeforeTheCall(t *testing.T) {
	w, now := cutWorld(t)
	w.reserves("+a", "-a")
	w.gh.repo.rerunDown = errors.New("502")
	w.run(t)
	*now = now.Add(model.CIStartGrace - time.Millisecond)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	*now = now.Add(time.Millisecond)
	w.gh.repo.rerunDown = nil
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Len(t, w.gh.repo.reran, 1)
	*now = now.Add(model.CIStartGrace)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Len(t, w.gh.repo.reran, 1)
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "did not start")
	w.noBack(t)
}
