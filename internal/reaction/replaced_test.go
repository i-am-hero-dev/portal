package reaction

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// halt is everything that a stop touches, over the records of a world. It writes down
// what was done, and fails at the step fails, after nothing was done there.
type halt struct {
	*world
	did   []string
	fails string
}

func (h *halt) step(name string) error {
	if h.fails == name {
		return errors.New(name + " failed")
	}
	h.did = append(h.did, name)
	return nil
}

func (h *halt) EndAttempt(_ context.Context, id, run bson.ObjectID, problem string) (bool, error) {
	if err := h.step("end"); err != nil {
		return false, err
	}
	for _, r := range h.stored {
		if a := r.Last(); r.ID == id && a.RunID == run && a.Problem == "" {
			a.Problem = problem
			return true, nil
		}
	}
	return false, nil
}

func (h *halt) AtWork(ctx context.Context, task bson.ObjectID) ([]Record, error) {
	all, err := h.ByTask(ctx, task)
	return slices.DeleteFunc(all, func(r Record) bool { return !r.stopping() }), err
}

func (h *halt) Drop(_ context.Context, id bson.ObjectID) error {
	for _, r := range h.stored {
		r.Stale = r.Stale || (r.ID == id && r.State == StateRequested)
	}
	return nil
}

// haltSessions are the Codex sessions and haltRuns the runs; both stop a reviewer.
type (
	haltRecords struct {
		Records
		*halt
	}
	haltSessions struct {
		CodexSessions
		h *halt
	}
	haltRuns struct {
		Runs
		h *halt
	}
	haltSeat struct{ h *halt }
)

func (r haltRecords) EndAttempt(ctx context.Context, id, run bson.ObjectID, why string) (bool, error) {
	return r.halt.EndAttempt(ctx, id, run, why)
}
func (r haltRecords) Get(_ context.Context, id bson.ObjectID) (*Record, error) {
	return r.stored[slices.IndexFunc(r.stored, func(o *Record) bool { return o.ID == id })], nil
}
func (s haltSessions) Drop(context.Context, *Record, *Attempt) error { return s.h.step("drop") }
func (s haltRuns) Stop(context.Context, string, bson.ObjectID, string) error {
	return s.h.step("drop")
}
func (s haltSeat) StartReview(context.Context, string, *task.ReviewStartInput) (*taskmodel.ReviewHold, error) {
	return nil, errors.New("not here")
}
func (s haltSeat) EndReview(context.Context, string, string) error { return s.h.step("seat") }

func (h *halt) stopper() *Stopper {
	records, seats := haltRecords{halt: h}, &Seats{Reviews: haltSeat{h}}
	return &Stopper{
		Records: h, Deliveries: h.world, Log: zap.NewNop(),
		Codex:    &Codex{Records: records, Sessions: haltSessions{h: h}, Seats: seats},
		Reviewer: &Reviewer{Records: records, Runs: haltRuns{h: h}, Seats: seats},
		Wake:     func(context.Context, bson.ObjectID) error { return h.step("wake") },
	}
}

// running is a review of sha that a reviewer is at.
func running(taskID bson.ObjectID, review, sha string) *Record {
	return &Record{ID: bson.NewObjectID(), TenantID: "alice", TaskID: taskID, Repo: "acme/shop", SHA: sha, Review: review, State: StateRequested, Attempts: []Attempt{{RunID: bson.NewObjectID()}}}
}

var stopped = []string{"drop", "end", "seat", "wake"}

// The workflow of the old review does nothing here: the plan does not wait for it.
func TestPlan_StopsTheReplacedReviewBeforeTheNext(t *testing.T) {
	for _, review := range []string{tasktier.ReviewCodex, tasktier.ReviewCheck} {
		w, tk := besideAnother(taskmodel.CommitRef{SHA: shaA}), demoTask()
		old, ended, unasked := running(tk.ID, review, shaB), running(tk.ID, review, shaB), running(tk.ID, review, shaB)
		ended.State, unasked.Attempts = StateOK, nil
		w.stored = []*Record{old, ended, unasked}
		h, p := &halt{world: w}, w.planner()
		p.Stop = h.stopper().Stop

		got, err := p.Plan(t.Context(), tk, "alice", nil, true)
		require.NoError(t, err)
		require.Len(t, got, 1, "started by the caller, so after the stop")
		assert.Equal(t, shaA, got[0].SHA)
		assert.True(t, old.Stale && ended.Stale && unasked.Stale)
		assert.Equal(t, stopped, h.did, "only the one that runs, the run first and the place last")
		assert.Equal(t, replacedBy, old.Last().Problem)

		_, err = p.Plan(t.Context(), tk, "alice", nil, true)
		require.NoError(t, err)
		assert.Equal(t, stopped, h.did, "once")
	}
}

func TestPlan_NothingStartsBeforeTheStop(t *testing.T) {
	plans := map[string]func(p *Planner, tk *taskmodel.Task) ([]*Record, error){
		"a hand-over": func(p *Planner, tk *taskmodel.Task) ([]*Record, error) {
			return p.Plan(t.Context(), tk, "alice", nil, true)
		},
		"a fix": func(p *Planner, tk *taskmodel.Task) ([]*Record, error) {
			return p.PlanFixes(t.Context(), tk, "alice", []Fix{{Repo: "acme/shop", SHA: shaA, PR: 1, Commits: []string{shaA}}})
		},
	}
	for name, plan := range plans {
		t.Run(name, func(t *testing.T) {
			w, tk := besideAnother(taskmodel.CommitRef{SHA: shaA}), demoTask()
			w.record.PRs = w.record.PRs[:1]
			w.stored = []*Record{running(tk.ID, tasktier.ReviewCodex, shaB)}
			h, p := &halt{world: w, fails: "drop"}, w.planner()
			p.Stop = h.stopper().Stop
			got, err := plan(p, tk)
			require.ErrorIs(t, err, errNotStopped)
			assert.Empty(t, got)

			h.fails = "" // the plan is retried; the old record is stale already
			got, err = plan(p, tk)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, shaA, got[0].SHA)
			assert.Equal(t, stopped, h.did)
		})
	}
}

func TestStop_AStopThatFailedHalfwayIsRepeated(t *testing.T) {
	for _, review := range []string{tasktier.ReviewCodex, tasktier.ReviewCheck, tasktier.ReviewSecurity} {
		tk := demoTask()
		old, other := running(tk.ID, review, shaA), running(tk.ID, review, shaB)
		old.Stale = true
		h := &halt{world: &world{stored: []*Record{old, other}}, fails: "end"}
		require.ErrorIs(t, h.stopper().Stop(t.Context(), tk.ID), errNotStopped)
		assert.Equal(t, []string{"drop"}, h.did)

		h.did, h.fails = nil, "wake" // a lost signal undoes nothing
		require.NoError(t, h.stopper().Stop(t.Context(), tk.ID))
		want := []string{"drop", "end", "seat"}
		if review == tasktier.ReviewSecurity {
			want = want[:2] // it has no place
		}
		assert.Equal(t, want, h.did)
		assert.Empty(t, other.Last().Problem, "the review of the present commit goes on")
	}
}

// The pull request 1 went from shaA to shaB.
func TestHeadsReplaced(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r *Record, rec *deliverymodel.Delivery)
		stays  bool
	}{
		"the earlier head": {change: func(*Record, *deliverymodel.Delivery) {}},
		"back at it again": {stays: true, change: func(_ *Record, rec *deliverymodel.Delivery) {
			rec.PRs[0].HeadSHA, rec.PRs[0].OldHeads = shaA, []string{shaA, shaB}
		}},
		"the head of another open pull request": {stays: true, change: func(_ *Record, rec *deliverymodel.Delivery) { rec.PRs = append(rec.PRs, openPR(2, shaA)) }},
		"another pull request moved":            {stays: true, change: func(_ *Record, rec *deliverymodel.Delivery) { rec.PRs[0].Number = 2 }},
		"another repo":                          {stays: true, change: func(r *Record, _ *deliverymodel.Delivery) { r.Repo = "acme/docs" }},
		"a commit nobody knows of":              {stays: true, change: func(_ *Record, rec *deliverymodel.Delivery) { rec.PRs[0].OldHeads = nil }},
		"pushed to the default branch":          {stays: true, change: func(r *Record, _ *deliverymodel.Delivery) { r.Pushed = true }},
		"for the release":                       {stays: true, change: func(r *Record, _ *deliverymodel.Delivery) { r.ForRelease = true }},
		"it has its verdict":                    {stays: true, change: func(r *Record, _ *deliverymodel.Delivery) { r.State = StateBack }},
	} {
		t.Run(name, func(t *testing.T) {
			tk, pr := demoTask(), openPR(1, shaB)
			pr.OldHeads = []string{shaA}
			r := running(tk.ID, tasktier.ReviewCodex, shaA)
			h := &halt{world: &world{stored: []*Record{r}, record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}}}
			tc.change(r, h.record)
			for range 2 { // told of twice
				require.NoError(t, h.stopper().HeadsReplaced(tenant.Set(t.Context(), "alice"), tk.ID, "Acme/Shop", []int{1}))
			}
			assert.Equal(t, !tc.stays, r.Stale)
			if tc.stays {
				assert.Empty(t, h.did)
			} else {
				assert.Equal(t, stopped, h.did)
			}
		})
	}
	h := &halt{world: &world{}}
	require.NoError(t, h.stopper().HeadsReplaced(tenant.Set(t.Context(), "alice"), bson.NewObjectID(), "acme/shop", []int{1}), "no delivery record")
}

// Neither the read of the tier nor the wait for a hand-over comes before the stop, and a
// stop that failed is told to the caller, who tries again.
func TestHeadMoved_StopsTheReplacedReviewFirst(t *testing.T) {
	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusInProgress} {
		tk, flow := demoTask(), &mocks.Client{}
		tk.Status = status
		var did []string
		flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-pushed-"+tk.ID.Hex(), mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Run(func(mock.Arguments) { did = append(did, "next") }).Return(nil, nil)
		flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-plan-"+tk.ID.Hex(), mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Run(func(mock.Arguments) { assert.NotEqual(t, []string{"stop"}, did, "no plan before the stop") }).Return(nil, nil).Maybe()
		h := &HeadMoved{Hook: Hook{Next: &tierRead{task: tk}, Start: &Starter{TC: flow}}, Tasks: &tierRead{task: tk}, Records: &tierRead{task: tk}}
		fails := errNotStopped
		h.Replaced = func(_ context.Context, id bson.ObjectID, repo string, prs []int) error {
			assert.True(t, id == tk.ID && repo == "acme/shop" && slices.Equal(prs, []int{7}))
			did = append(did, "stop")
			return fails
		}
		ctx, moves := tenant.Set(t.Context(), "alice"), delivery.HeadMoves(h)
		require.ErrorIs(t, moves.HeadMoved(ctx, tk.ID, "acme/shop", []int{7}), errNotStopped)
		assert.Equal(t, []string{"stop"}, did, status+": neither a review nor its wait begins")
		fails = nil
		require.NoError(t, moves.HeadMoved(ctx, tk.ID, "acme/shop", []int{7}), "the caller tries again")
		assert.Equal(t, []string{"stop", "stop", "next"}, did, status)
	}
}
