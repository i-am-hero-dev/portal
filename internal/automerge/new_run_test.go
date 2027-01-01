package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// listedRuns are the runs of workflows by their suite, beside what the checks say of them.
type listedRuns struct {
	runs    map[int64]WorkflowRun
	runsErr error
	// unlisted is the suite of a run that is not in the list yet.
	unlisted int64
}

func (r *fakeRepo) Commits(context.Context, int) ([]Commit, error) {
	if r.listing != nil {
		r.listing()
	}
	return r.commits, nil
}

// WorkflowRuns has a run of the workflow 1 for each suite of the checks, unless the test
// says something else of it.
func (r *fakeRepo) WorkflowRuns(context.Context, string) (out []WorkflowRun, err error) {
	seen := map[int64]bool{0: true, r.unlisted: true}
	for i := range r.checks {
		c := &r.checks[i]
		if _, told := r.runs[c.Suite]; told || seen[c.Suite] {
			continue
		}
		seen[c.Suite] = true
		out = append(out, WorkflowRun{ID: c.Suite, Suite: c.Suite, Workflow: 1, Attempt: 1, Event: "pull_request", Status: c.Status, Conclusion: c.Conclusion, PullRequests: []PRNumber{{Number: 7}}})
	}
	for suite, run := range r.runs {
		run.ID, run.Suite = suite, suite
		if run.PullRequests == nil {
			run.PullRequests = []PRNumber{{Number: 7}}
		}
		out = append(out, run)
	}
	for i := range out {
		out[i].Path = workflowPath(out[i].Workflow)
	}
	return out, r.runsErr
}

// cutCIWorld is a pull request with an ok whose check build, which the label ci starts,
// hit its limit. Each run of its workflow has a suite of its own.
func cutCIWorld(t *testing.T) (w *world, now *time.Time) {
	t.Helper()
	w, now = cutWorld(t)
	w.gh.repo.rules.CI, w.gh.repo.pr.Labels = byLabel, []string{"ci"}
	w.gh.repo.checks[1].Suite = 1
	w.gh.repo.runs = map[int64]WorkflowRun{}
	return w, now
}

// newRun lists another run of ci beside the first, as GitHub does.
func (w *world) newRun(id int64, status, conclusion, log string) {
	w.gh.repo.checks = w.gh.repo.checks[:2:2]
	w.addCheck(id, "build", status, conclusion, log)
}

// addCheck lists a check of the run with this suite.
func (w *world) addCheck(suite int64, name, status, conclusion, log string) {
	c := w.job(suite*10+int64(len(w.gh.repo.checks)), name, conclusion, log)
	c.Suite, c.Status = suite, status
	w.gh.repo.checks = append(w.gh.repo.checks, c)
}

// otherWorkflow says that the run with this suite is none of ci.
func (w *world) otherWorkflow(suite int64) {
	w.gh.repo.runs[suite] = WorkflowRun{Workflow: 2, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success"}
}

func (w *world) onceByLabel(t *testing.T, name string) {
	t.Helper()
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled, name)
	assert.Empty(t, w.gh.repo.reran, "%s: no job of the old run", name)
}

func (w *world) nothingStarted(t *testing.T, name string) {
	t.Helper()
	assert.Empty(t, w.gh.repo.labelled, name)
	assert.Empty(t, w.gh.repo.reran, name)
}

func TestNewRun_TestsTheCurrentMain(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	assert.Equal(t, Result{Action: ActionWait, Reason: rerunPutWait}, w.run(t))
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.onceByLabel(t, "the label went off and on")
	w.noBack(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "the check runs once more")
	w.drop(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels, "a push event that comes late leaves it")
}

func TestNewRun_NoThirdRun(t *testing.T) {
	w, now := cutCIWorld(t)
	w.reserves("+a", "-a", "-a", "+b", "-a", "-b", "-a", "-b")
	w.run(t)
	w.newRun(200, "in_progress", "", "")
	assert.Equal(t, ActionWait, w.run(t).Action)
	w.newRun(200, "completed", "failure", limitLog)
	for range 3 {
		assert.Equal(t, ActionBlock, w.run(t).Action)
		*now = now.Add(model.CIAskAgain)
	}
	w.onceByLabel(t, "")
	w.noBack(t)
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "take the label ci off the pull request and put it on again")
}

func TestNewRun_IsJudged(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.newRun(200, "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)

	w, _ = cutCIWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.newRun(200, "completed", "failure", failedLog)
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	w.onceByLabel(t, "")
}

func TestNewRun_TwoLooksAtOnce(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.unlabelling = func() { assert.Equal(t, rerunWait, w.run(t).Reason) }
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	w.onceByLabel(t, "")
}

func TestNewRun_LostAnswer(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.labelFail = errors.New("no answer")
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Empty(t, w.tasks.comments, "nobody knows yet")
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.newRun(200, "completed", "failure", limitLog)
	assert.Equal(t, ActionBlock, w.run(t).Action, "it was the second run")
	w.onceByLabel(t, "")
	require.Len(t, w.tasks.comments, 2)
	assert.Contains(t, w.tasks.comments[0], "the check runs once more")
}

func TestNewRun_ARunIsThereAlready(t *testing.T) {
	for name, at := range map[string]func(w *world, do func()){
		"before the label goes": func(w *world, do func()) { w.act.Reviews = &pushingReviews{then: do} },
		"while it is off":       func(w *world, do func()) { w.gh.repo.unlabelling = do },
	} {
		w, _ := cutCIWorld(t)
		at(w, func() { w.newRun(150, "in_progress", "", "") })
		assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t), name)
		w.act.Reviews = &fakeReviews{}
		assert.Equal(t, ActionWait, w.run(t).Action, "%s: it goes on", name)
		w.newRun(150, "completed", "failure", limitLog)
		assert.Equal(t, ActionBlock, w.run(t).Action, "%s: that was the second one", name)
		w.nothingStarted(t, name)
	}
}

func TestNewRun_AChangeJustBefore(t *testing.T) {
	for name, change := range map[string]func(*world, *movingReviews){
		"a push":     func(w *world, _ *movingReviews) { w.gh.repo.pr.HeadSHA = sha2 },
		"a conflict": func(w *world, _ *movingReviews) { w.gh.repo.pr.MergeableState = "dirty" },
		"maybe one":  func(w *world, _ *movingReviews) { w.gh.repo.pr.MergeableState = "unknown" },
		"a back": func(_ *world, rv *movingReviews) {
			rv.version, rv.hold = "2", reaction.Hold{Why: "said back", Settled: true}
		},
		"GitHub fails": func(w *world, _ *movingReviews) { w.gh.repo.prErr = errors.New("502") },
	} {
		for _, last := range []bool{false, true} {
			w, _ := cutCIWorld(t)
			rv := &movingReviews{}
			w.act.Reviews = rv
			do := func() { change(w, rv) }
			if last {
				w.lastRead(do)
			} else {
				w.gh.repo.reading = func() { w.gh.repo.reading = do }
			}
			res, err := w.act.Run(context.Background(), w.in)
			assert.Equal(t, name == "GitHub fails", IsUnreadable(err), name)
			assert.NotEqual(t, rerunPutWait, res.Reason, name)
			assert.Empty(t, w.gh.repo.labelled, name)
			assert.Empty(t, w.recs.rec.Reruns, "%s: the try is taken back", name)
			if !last {
				assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels, name)
			}
		}
	}
}

// A look at an older head comes after the checks of the newer one were asked for.
func TestNewRun_ALateLookLeavesTheNewHead(t *testing.T) {
	w, now := cutCIWorld(t)
	w.gh.repo.reading = func() {
		w.gh.repo.reading = func() {
			w.gh.repo.pr.HeadSHA = sha2
			w.asked(&model.CIAsk{Repo: "alice/portal", Number: 7, SHA: sha2, At: *now, Put: true})
		}
	}
	w.run(t)
	assert.Equal(t, sha2, w.recs.rec.CIAskOf("alice/portal", 7).SHA)
	w.drop(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
}
