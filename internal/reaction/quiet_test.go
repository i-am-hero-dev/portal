package reaction

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type (
	testEnv = testsuite.TestWorkflowEnvironment
	happens = map[time.Duration]func(*testEnv)
)

// inReview is a task whose pull request 7 has shaA, handed over long ago, its review gone on.
func inReview(t *testing.T) *pushedWorld {
	w := newPushedWorld(t)
	w.said, w.report.CreatedAt = nil, noon
	w.move(taskmodel.StatusReview, noon)
	w.openPR(shaA)
	return w
}

func (w *pushedWorld) move(to string, at time.Time) {
	w.task.StatusHistory = append(w.task.StatusHistory, taskmodel.StatusChange{From: w.task.Status, To: to, ChangedAt: at})
	w.task.Status = to
}

// sendBack is a review of sha that sends the task back now.
func (w *pushedWorld) sendBack(sha string) {
	w.verdict(taskmodel.ReviewBack, sha, w.now())
	w.move(taskmodel.StatusInProgress, w.now())
}

// head records a push to pull request n as the webhook does, and tells nobody yet.
func (w *pushedWorld) head(n int, sha string) {
	pr := w.record.FindPR("acme/shop", n)
	next := *pr
	next.HeadSHA, next.At = sha, w.now()
	w.record.SetPR(&next)
	w.github[n] = w.record.FindPR("acme/shop", n).Live()
	for _, r := range w.stored { // see Stopper.HeadsReplaced
		r.Stale = r.Stale || r.SHA != sha && slices.Contains(pr.OldHeads, r.SHA)
	}
}

func (w *pushedWorld) signal(env *testEnv, n int) {
	env.SignalWorkflow(pushedSignal, Push{Repo: "acme/shop", PR: n, At: w.record.FindPR("acme/shop", n).HeadAt})
}

func (w *pushedWorld) pushTo(env *testEnv, n int, sha string) { w.head(n, sha); w.signal(env, n) }

// gate asks for the merge of the head, as the auto-merge does, and returns why it waits.
func (w *pushedWorld) gate(sha string) string {
	p := w.planner()
	p.Said = w
	g := &Gate{Records: w.world, Plan: p, Ask: func(ctx context.Context, _ *taskmodel.Task, h Head) error {
		return w.plan(ctx, PlanInput{TenantID: "alice", Person: "alice", Head: &h})
	}}
	h, err := g.MergeHold(w.t.Context(), w.task, "acme/shop", sha, nil)
	require.NoError(w.t, err)
	return h.Why
}

func (w *pushedWorld) handOverNow(sha string) {
	w.report, w.task.Status = handOver(taskmodel.CommitRef{SHA: sha}), taskmodel.StatusReview
	w.report.CreatedAt = w.now()
	require.NoError(w.t, w.plan(w.t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
}

func (w *pushedWorld) planned() (shas []string) {
	for _, r := range w.stored {
		shas = append(shas, r.SHA)
	}
	return shas
}

const justBefore = Grace - time.Second

func (w *pushedWorld) nothingYet(*testEnv) { assert.Empty(w.t, w.stored, "too early") }

func TestQuiet_ThreePushesOneReview(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0:                          func(env *testEnv) { w.pushTo(env, 7, shaB) },
		2 * time.Minute:            func(env *testEnv) { w.pushTo(env, 7, shaA) },
		4 * time.Minute:            func(env *testEnv) { w.pushTo(env, 7, shaC) },
		4*time.Minute + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{4*time.Minute + Grace}, w.startedAt)
	assert.Equal(t, started(shaC), w.launched)
}

func TestQuiet_AHandOverEndsTheWait(t *testing.T) {
	for name, do := range map[string]func(w *pushedWorld){
		"a report that names it": func(w *pushedWorld) { w.handOverNow(shaB) },
		"a report that names no commit": func(w *pushedWorld) { // the last one that names some is the old one
			w.later = append(w.later, &taskmodel.Comment{CreatedAt: w.now()})
			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
		},
		"a report that names an older one": func(w *pushedWorld) { w.handOverNow(shaA) },
		"a move to review": func(w *pushedWorld) {
			w.task.StatusHistory = append(w.task.StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusReview, ChangedAt: w.now()})
			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
		},
	} {
		for at, when := range map[time.Duration]string{0: "with the push", time.Minute: "during the wait"} {
			t.Run(name+" "+when, func(t *testing.T) {
				w := inReview(t)
				w.steps(happens{
					0: func(env *testEnv) { w.pushTo(env, 7, shaB); w.nothingYet(env) },
					at + time.Millisecond: func(*testEnv) {
						do(w)
						assert.Equal(t, started(shaB), w.launched, "at once")
					},
				})
				assert.Equal(t, started(shaB), w.launched, "none later")
				assert.Equal(t, []string{shaB}, w.planned())
			})
		}
	}
}

// The look decided to plan the head; the hand-over is planned before that plan, or after it.
func TestQuiet_AHandOverAsTheWaitEnds(t *testing.T) {
	for _, first := range []bool{true, false} {
		w := inReview(t)
		if first {
			w.between = func() { w.between = nil; w.handOverNow(shaB) }
		}
		w.steps(happens{0: func(env *testEnv) { w.pushTo(env, 7, shaB) }})
		if !first {
			w.handOverNow(shaB)
		}
		assert.Equal(t, []string{shaB}, w.planned(), "one record, so one review")
	}
}

func TestQuiet_ABackBetweenTwoPushes(t *testing.T) {
	w := inReview(t)
	w.every = false // a fix after a back is read all the same
	w.steps(happens{
		0:                          func(env *testEnv) { w.pushTo(env, 7, shaB) },
		time.Minute:                func(*testEnv) { w.sendBack(shaA) },
		2 * time.Minute:            func(env *testEnv) { w.pushTo(env, 7, shaC) },
		2*time.Minute + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{2*time.Minute + Grace}, w.startedAt)
	assert.Equal(t, started(shaC), w.launched)
}

func TestQuiet_TheGateDoesNotEndTheWait(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0: func(env *testEnv) { w.pushTo(env, 7, shaB) },
		justBefore: func(env *testEnv) {
			assert.Contains(t, w.gate(shaB), "has not started yet", "the merge stays held")
			w.nothingYet(env)
		},
		Grace: func(*testEnv) { assert.NotEmpty(t, w.gate(shaB)) },
	})
	assert.Equal(t, []string{shaB}, w.planned())
}

func TestQuiet_AnOldSignalChangesNothing(t *testing.T) {
	w := inReview(t)
	var old Push
	w.steps(happens{
		0:           func(env *testEnv) { w.pushTo(env, 7, shaB); old = Push{Repo: "acme/shop", PR: 7, At: w.now()} },
		time.Minute: func(env *testEnv) { w.pushTo(env, 7, shaC) },
		2 * time.Minute: func(env *testEnv) {
			env.SignalWorkflow(pushedSignal, old) // late
			w.signal(env, 7)                      // twice
		},
		time.Minute + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{time.Minute + Grace}, w.startedAt)
	assert.Equal(t, started(shaC), w.launched)
}

func TestQuiet_TheTimerOfAnOlderHead(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0:                          func(env *testEnv) { w.pushTo(env, 7, shaB) },
		2 * time.Minute:            func(*testEnv) { w.head(7, shaC) }, // the word of it is lost
		2*time.Minute + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{2*time.Minute + Grace}, w.startedAt)
	assert.Equal(t, started(shaC), w.launched)
}

func TestQuiet_GitHubIsAhead(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0:           func(env *testEnv) { w.pushTo(env, 7, shaB) },
		time.Minute: func(*testEnv) { w.github[7] = deliverymodel.Live{SHA: shaC, State: deliverymodel.PROpen} },
		Grace + time.Second: func(env *testEnv) {
			assert.Equal(t, 1, w.read, "the pull request is read again")
			w.nothingYet(env)
			w.pushTo(env, 7, shaC)
		},
		Grace + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{2*Grace + time.Second}, w.startedAt)
	assert.Equal(t, []string{shaC}, w.planned())
}

func TestQuiet_ClosedMeanwhile(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0:           func(env *testEnv) { w.pushTo(env, 7, shaB) },
		time.Minute: func(*testEnv) { w.task.Status = taskmodel.StatusDone },
	})
	assert.Empty(t, w.stored)

	pr := inReview(t)
	pr.steps(happens{
		0:           func(env *testEnv) { pr.pushTo(env, 7, shaB) },
		time.Minute: func(*testEnv) { pr.record.PRs[0].State = deliverymodel.PRClosed },
	})
	assert.Empty(t, pr.stored)
}
