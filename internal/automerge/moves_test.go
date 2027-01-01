package automerge

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// other adds a second open pull request of the task, #8, and what was said of it.
func (w *world) other(outcome string) {
	w.recs.rec.PRs = append(w.recs.rec.PRs,
		model.PR{Repo: "Alice/Portal", Number: 7, State: model.PROpen, Branch: "hero/HERO-9", HeadSHA: sha1},
		model.PR{Repo: "alice/portal", Number: 8, State: model.PROpen, Branch: "fix/HERO-9", HeadSHA: "2222222222222222222222222222222222222222"})
	if outcome != "" {
		w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 8, SHA: w.recs.rec.PRs[1].HeadSHA, Outcome: outcome, At: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)})
	}
}

func change(by, sentBack string) taskmodel.StatusChange {
	return taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: by, SentBackAt: sentBack}
}

// The merge of one pull request says nothing about another that needs work.
func TestMerge_BringsBackOnlyWhatNeedsNoWork(t *testing.T) {
	for name, tc := range map[string]struct {
		other string // what was said of #8, "-" for no #8
		last  taskmodel.StatusChange
		moves []string
	}{
		"the only one":                        {"-", change("alice", ""), []string{taskmodel.StatusReview}},
		"the other has a conflict":            {model.AutoMergeConflict, change(model.AutoMergeActor, ""), nil},
		"the other has a failed check":        {model.AutoMergeCheckFailed, change(model.AutoMergeActor, ""), nil},
		"this one was the broken one":         {model.AutoMergeNotMerged, change(model.AutoMergeActor, ""), []string{taskmodel.StatusReview}},
		"a review sent it back":               {"", change(model.AutoMergeActor, sha1), nil},
		"somebody works on it, the other too": {"", change("alice", ""), nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusInProgress)
			w.tasks.task.StatusHistory = []taskmodel.StatusChange{tc.last}
			if tc.other != "-" {
				w.other(tc.other)
			}
			assert.Equal(t, ActionMerge, w.run(t).Action)
			assert.Equal(t, tc.moves, w.tasks.moves)
		})
	}
}

// First one merges, then the other fails: the task goes back to work and stays there.
func TestMerge_ThenTheOtherFails(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.other("")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Empty(t, w.tasks.moves)

	w.gh.repo.pr = okPR()
	w.gh.repo.pr.MergeableState = "dirty"
	w.act.Runs = fakeRuns{prs: []RunPR{{Repo: "alice/portal", Number: 8, URL: "https://github.com/alice/portal/pull/8"}}}
	w.in.PR = 8
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
}

// A status that could not be written is written by the next try, on both ways.
func TestMove_AFailedWriteIsTriedAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		from, to, state string
		err             error
	}{
		"back to work":           {taskmodel.StatusReview, taskmodel.StatusInProgress, "dirty", errors.New("db down")},
		"to review":              {taskmodel.StatusInProgress, taskmodel.StatusReview, "clean", errors.New("db down")},
		"others were faster":     {taskmodel.StatusReview, taskmodel.StatusInProgress, "dirty", taskdomain.ErrTaskChanged},
		"to review, others were": {taskmodel.StatusInProgress, taskmodel.StatusReview, "clean", taskdomain.ErrTaskChanged},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, tc.from)
			if tc.from == taskmodel.StatusReview {
				w.reserves("+a", "-a")
			}
			w.gh.repo.pr.MergeableState = tc.state
			w.tasks.refuse = []error{tc.err}
			_, err := w.act.Run(t.Context(), w.in)
			require.ErrorIs(t, err, tc.err, "Temporal tries again")
			assert.Empty(t, w.tasks.comments, "nothing is told that did not happen")

			w.run(t)
			assert.Equal(t, []string{tc.to}, w.tasks.moves)
			require.Len(t, w.tasks.comments, 1)
			w.run(t)
			assert.Len(t, w.tasks.moves, 1)
			assert.Len(t, w.tasks.comments, 1)
		})
	}
}

// A workflow that has no such step is an answer, not a failure.
func TestMove_ARefusalIsNotTriedAgain(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.MergeableState = "dirty"
	w.tasks.refuse = []error{errx.Validation("no such step")}
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Empty(t, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.NotContains(t, w.tasks.comments[0], "back in progress")
}

// It needs the owner, and its author still has to repair it.
func TestMerge_AnOwnersPullRequestThatIsBroken(t *testing.T) {
	failed := Check{Name: "e2e", Status: "completed", Conclusion: "failure"}
	for name, tc := range map[string]struct {
		state  string
		checks []Check
		want   Action
		why    string
	}{
		"conflict":              {"dirty", nil, ActionFail, "conflicts with main"},
		"failed check":          {"blocked", append(okChecks(), failed), ActionFail, "check e2e failure"},
		"still running":         {"blocked", append(okChecks(), Check{Name: "e2e", Status: "in_progress"}), ActionWait, "still running"},
		"no checks":             {"blocked", nil, ActionBlock, "no checks reported"},
		"nothing wrong":         {"clean", okChecks(), ActionBlock, model.OwnerMergesWait},
		"GitHub does not know":  {"unknown", okChecks(), ActionWait, mergeableWait},
		"failed, state unknown": {"unknown", []Check{failed}, ActionWait, mergeableWait},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = []string{".iamhero/run.yaml"}, 1, 1
			w.gh.repo.pr.MergeableState, w.gh.repo.checks = tc.state, tc.checks
			res := w.run(t)
			assert.Equal(t, tc.want, res.Action, res.Reason)
			assert.Contains(t, res.Reason, tc.why)
			assert.Empty(t, w.gh.repo.merges)
			if tc.want == ActionFail {
				assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
			} else {
				assert.Empty(t, w.tasks.moves)
			}
		})
	}
}

// The orchestrator knows this reason by its first words.
func TestOwnerMerges_BeginsWithTheKnownWords(t *testing.T) {
	for _, p := range []PRState{{Files: []string{".githooks/pre-push"}}, {RulesProblem: "line 2"}} {
		assert.Regexp(t, "^"+model.OwnerMergesWait, p.ownerMerges())
	}
}
