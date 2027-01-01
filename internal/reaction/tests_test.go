package reaction

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/temporaltest"
)

// line stands for the trains: green are the commits that wait for no tests.
type line struct {
	green   map[string]bool
	fail    error
	noBegin error
	named   bool
	asked   []*testtrain.Asked
	during  func() // happens while the tests are queued
	turns   int64
	done    []int64 // what was settled, in this order
	ended   int64   // the last turn that was settled
}

func (l *line) Begin(context.Context, string, bson.ObjectID) (int64, error) {
	if l.noBegin != nil {
		return 0, l.noBegin
	}
	l.turns++
	return l.turns, nil
}

func (l *line) Settle(_ context.Context, _ string, _ bson.ObjectID, asked, turn int64) error {
	l.ended = turn
	l.done = append(l.done, asked)
	return nil
}

func (l *line) Pending(context.Context, string, bson.ObjectID) (bool, error) {
	return l.turns > l.ended, nil
}

func (l *line) Named(context.Context, string, []string) (bool, error) { return l.named, nil }

func (l *line) Plan(_ context.Context, a *testtrain.Asked) (ready []testtrain.Head, err error) {
	l.asked = append(l.asked, a)
	for _, h := range a.Heads {
		if l.green[h.SHA] {
			ready = append(ready, h)
		}
	}
	if l.during != nil {
		l.during()
	}
	return ready, l.fail
}

type planned struct {
	*Worker
	w        *world
	d        *desk
	l        *line
	launched []string
}

func newPlanned(w *world) *planned {
	p := &planned{w: w, d: newDesk(""), l: &line{named: true, green: map[string]bool{}}}
	w.repos = []string{"acme/shop"}
	w.commits = map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}, {SHA: shaB, At: noon.Add(1)}}}
	p.Worker = &Worker{
		Effects: &Effects{Records: p.d, Tasks: deskTasks{p.d}, Said: p.d, Deliveries: p.d, Merge: p.d, Owner: p.d}, Planner: w.planner(), Trains: p.l,
		Launch: func(_ context.Context, r *Record) error { p.launched = append(p.launched, r.SHA); return nil },
	}
	p.Codex = &Codex{Records: p.d, Sessions: p.d, Room: p.d, Effects: p.Effects}
	return p
}

func (p *planned) handOver(t *testing.T) { p.asked(t, func(*testsuite.TestWorkflowEnvironment) {}) }

// asked runs the plan of the hand-over with the number 1.
func (p *planned) asked(t *testing.T, with func(env *testsuite.TestWorkflowEnvironment)) {
	t.Helper()
	env := temporaltest.NewEnv()
	p.Register(env)
	with(env)
	env.ExecuteWorkflow(PlanWorkflowName, PlanInput{TenantID: "alice", TaskID: bson.NewObjectID().Hex(), Person: "bob", Asked: 1})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}

func TestWorker_AHandOverQueuesItsKinds(t *testing.T) {
	report := handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB})
	report.ID = bson.NewObjectID()
	p := newPlanned(&world{every: true, report: report, record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(7, shaB)}}})
	p.handOver(t)
	require.Len(t, p.l.asked, 1)
	a := p.l.asked[0]
	assert.Equal(t, []testtrain.Head{{Repo: "acme/shop", SHA: shaB, PR: 7, Commits: []string{shaA, shaB}}}, a.Heads)
	assert.Equal(t, "bob", a.Person)
	assert.Equal(t, report.ID, a.HandOver)
	assert.Len(t, p.w.stored, 1, "it holds the merge and the close already")
	assert.Empty(t, p.launched, "no review before the tests")

	p.l.green[shaB] = true
	p.handOver(t)
	assert.Equal(t, []string{shaB}, p.launched)
}

// A push is signalled while the plan of the hand-over runs: the end of that plan says
// nothing about the push.
func TestWorker_ThePlanSettlesWhatItWasAsked(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.asked(t, func(env *testsuite.TestWorkflowEnvironment) {
		p.l.during = func() {
			p.l.during = nil
			assert.Empty(t, p.l.done, "not before the trains are stored")
			env.SignalWorkflow(planSignal, PlanInput{TenantID: "alice", TaskID: bson.NewObjectID().Hex(), Person: "bob", Asked: 2})
		}
	})
	assert.Equal(t, []int64{1, 2}, p.l.done)
	require.Len(t, p.l.asked, 2)
	assert.Equal(t, int64(1), p.l.asked[0].Turn)
	assert.Equal(t, int64(2), p.l.asked[1].Turn)

	in := PlanInput{Asked: 3}
	assert.Equal(t, int64(4), in.withEarlier(&PlanInput{Asked: 4}).Asked)
}

// A project that asks for no reviews has its tests all the same.
func TestWorker_TestsWithoutReviews(t *testing.T) {
	p := newPlanned(&world{report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.handOver(t)
	require.Len(t, p.l.asked, 1)
	assert.Equal(t, shaA, p.l.asked[0].Heads[0].SHA)
	assert.Empty(t, p.w.stored)
	assert.Empty(t, p.launched)
}

// Neither reviews nor tests are asked for: a commit that cannot be found is nobody's
// business, as before there were tests.
func TestWorker_NothingIsAskedFor(t *testing.T) {
	for _, sha := range []string{shaA[:7], "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"} {
		p := newPlanned(&world{report: handOver(taskmodel.CommitRef{SHA: sha})})
		p.l.named = false
		p.handOver(t)
		assert.Empty(t, p.d.comments, sha)
		assert.Empty(t, p.l.asked)

		p.l.named = true
		p.closedLater(t)
		assert.NotEmpty(t, p.d.comments, "its tests could not be found")
	}
}

// The last job ends while the plan runs, so the plan still sees it as not ended: the look
// that follows it finds the record, which was stored before.
func TestWorker_GreenMeanwhile(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	train := &testtrain.Train{Repo: "acme/shop", SHA: shaA}
	p.l.during = func() { require.NoError(t, p.StartTested(t.Context(), train)) }
	p.handOver(t)
	assert.Equal(t, []string{shaA}, p.launched)

	p.launched = nil
	for _, change := range []func(r *Record){func(r *Record) { r.Stale = true }, func(r *Record) { r.State = StateOK }, func(r *Record) { r.SHA = shaB }, func(r *Record) { r.Repo = "acme/site" }} {
		had := *p.w.stored[0]
		change(p.w.stored[0])
		require.NoError(t, p.StartTested(t.Context(), train))
		assert.Empty(t, p.launched)
		*p.w.stored[0] = had
	}
}

// What is over and holds the task needs no tests to be told again.
func TestWorker_AnEndedReviewIsFinishedWithoutTests(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.handOver(t)
	p.w.stored[0].State = StateFailed
	p.handOver(t)
	assert.Equal(t, []string{shaA}, p.launched)
	require.Len(t, p.l.asked, 2)
	assert.Empty(t, p.l.asked[1].Heads)
	assert.Equal(t, map[string][]string{"acme/shop": {shaA}}, p.l.asked[1].Keep, "another commit counts no more")
}

// One repo has a bad file, the other could not be read just now: worth another try.
func TestOnlyKinds(t *testing.T) {
	bad, away := fmt.Errorf("read acme/shop: %w", fmt.Errorf("%w: %w", testtrain.ErrKinds, errors.New("no paths"))), errors.New("GitHub is away")
	for want, all := range map[bool][]error{true: {bad, errors.Join(bad), errors.Join(bad, bad), errors.Join(errors.Join(nil, bad), bad)}, false: {nil, away, errors.Join(bad, away), errors.Join(errors.Join(bad, away), nil)}} {
		for _, err := range all {
			assert.Equal(t, want, onlyKinds(err), "%v", err)
		}
	}
}

func TestWorker_WithoutTrainsAsBefore(t *testing.T) {
	p := newPlanned(&world{gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsMerge}}, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.Trains = nil
	p.handOver(t)
	assert.Equal(t, []string{shaA}, p.launched)
}
