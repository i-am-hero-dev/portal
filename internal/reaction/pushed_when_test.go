package reaction

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Pushed in review, sent back, pushed again: the last commit is an answer to the back,
// whatever the word that arrives is about.
func TestQuiet_ABackThenALateSignal(t *testing.T) {
	for title, want := range map[string][]string{"[wip] rounding (DEMO-1)": nil, "fix: rounding (DEMO-1)": {shaC}} {
		for name, late := range map[string]func(w *pushedWorld, env *testEnv){
			"never":          func(*pushedWorld, *testEnv) {},
			"after the wait": func(w *pushedWorld, env *testEnv) { w.signal(env, 7) },
			"that of the commit before": func(w *pushedWorld, env *testEnv) {
				env.SignalWorkflow(pushedSignal, Push{Repo: "acme/shop", PR: 7, At: w.from})
			},
		} {
			t.Run(title+" "+name, func(t *testing.T) {
				w := inReview(t)
				w.steps(happens{
					0:           func(env *testEnv) { w.pushTo(env, 7, shaB) },
					time.Minute: func(*testEnv) { w.sendBack(shaA) },
					2 * time.Minute: func(*testEnv) {
						w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: shaC, Title: title})
						w.head(7, shaC)
					},
					2*time.Minute + justBefore: func(env *testEnv) { w.nothingYet(env); late(w, env) },
				})
				assert.Equal(t, want, w.planned())
			})
		}
	}
}

func TestPushedInReview(t *testing.T) {
	at := func(m int) time.Time { return noon.Add(time.Duration(m) * time.Minute) }
	review := func(m int) taskmodel.StatusChange {
		return taskmodel.StatusChange{To: taskmodel.StatusReview, ChangedAt: at(m)}
	}
	work := func(m int) taskmodel.StatusChange {
		return taskmodel.StatusChange{To: taskmodel.StatusInProgress, ChangedAt: at(m)}
	}
	for name, tc := range map[string]struct {
		moves  []taskmodel.StatusChange
		push   int
		noBack bool
		want   bool
	}{ // the back is at 5
		"before the back":                       {moves: []taskmodel.StatusChange{review(1), work(5)}, push: 4, want: true},
		"in the millisecond of the back":        {moves: []taskmodel.StatusChange{review(1), work(6)}, push: 5, want: true},
		"between the back and its move":         {moves: []taskmodel.StatusChange{review(1), work(7)}, push: 6},
		"after the back":                        {moves: []taskmodel.StatusChange{review(1), work(5)}, push: 6},
		"handed over, then taken out of review": {moves: []taskmodel.StatusChange{review(1), work(5), review(7), work(9)}, push: 8, want: true},
		"as it was moved to review":             {moves: []taskmodel.StatusChange{work(5), review(7)}, push: 7, want: true},
		"worked on, nobody sent it back":        {moves: []taskmodel.StatusChange{review(1), work(2)}, push: 3, noBack: true},
		"never moved":                           {push: 6},
	} {
		back := at(5)
		if tc.noBack {
			back = time.Time{}
		}
		assert.Equal(t, tc.want, pushedInReview(&taskmodel.Task{StatusHistory: tc.moves}, at(tc.push), back), name)
	}
}

// mixed is a task with a fix on the default branch of one repo that answers a back, and a
// pull request in another one that is pushed to after the task was handed over.
func mixed(t *testing.T) *pushedWorld {
	w := newPushedWorld(t)
	w.old, w.said = true, nil
	w.move(taskmodel.StatusReview, noon)
	w.repos = append(w.repos, "acme/app")
	w.commits["acme/app"] = []Commit{{SHA: shaC, At: noon.Add(2 * time.Hour)}}
	w.record.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 9, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: shaA}}
	return w
}

func (w *pushedWorld) playMixed(then func(env *testEnv)) {
	w.steps(happens{
		0: func(env *testEnv) {
			w.verdict(taskmodel.ReviewBack, shaA, w.now().Add(-time.Minute))
			w.move(taskmodel.StatusInProgress, w.now().Add(-time.Minute))
			w.onMain(shaB, "fix: rounding (DEMO-1)")
			w.push(env, Push{Repo: "acme/shop", SHAs: []string{shaB}})
		},
		time.Minute: func(env *testEnv) {
			w.move(taskmodel.StatusReview, w.now())
			pr := w.record.PRs[0]
			pr.HeadSHA, pr.At = shaC, w.now()
			w.record.SetPR(&pr)
			w.github[9] = w.record.PRs[0].Live()
			env.SignalWorkflow(pushedSignal, Push{Repo: "acme/app", PR: 9, At: w.now()})
			then(env)
		},
	})
}

func TestPushed_AMixedBatchAcrossTheDeploy(t *testing.T) {
	w := mixed(t)
	w.playMixed(func(*testEnv) {})
	assert.ElementsMatch(t, []string{shaB, shaC}, w.planned())
}

func TestPushed_OnePartOfABatchFails(t *testing.T) {
	pr := mixed(t)
	pr.playMixed(func(env *testEnv) {
		pr.down = errors.New("no access")
		env.RegisterDelayedCallback(func() {
			assert.Contains(t, pr.planned(), shaB, "the fix does not wait for the pull request")
			assert.NotContains(t, pr.planned(), shaC)
			pr.down = nil
		}, graceBefore+2*time.Minute)
	})
	assert.ElementsMatch(t, []string{shaB, shaC}, pr.planned())

	fix := mixed(t)
	fix.playMixed(func(env *testEnv) {
		fix.task.ReviewHold = &taskmodel.ReviewHold{ExpiresAt: utc.Now().Add(1000 * time.Hour)}
		env.RegisterDelayedCallback(func() {
			assert.Contains(t, strings.Join(fix.planned(), " "), shaC, "the pull request does not wait for the fix")
			fix.task.ReviewHold = nil
		}, graceBefore+2*time.Minute)
	})
	require.Contains(t, fix.planned(), shaB)
}

// Both pushes answer the back: a pull request that cannot be read does not keep the fix on
// the default branch from its review.
func TestPushed_FixesOfABatchDoNotWaitForEachOther(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.openPR(shaC)
	w.down = errors.New("no access")
	_, err := w.pushed().Look(t.Context(), "alice", w.task.ID, []Push{headPush(), mainPush(shaB)})
	require.ErrorIs(t, err, w.down, "it is looked at again")
	assert.Equal(t, []string{shaB}, w.planned())
}
