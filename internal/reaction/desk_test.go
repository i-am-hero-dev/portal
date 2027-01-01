package reaction

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/utc"
)

// desk is a record with everything around it, in memory. It follows the same
// rules as the Mongo store.
type desk struct {
	hold        *taskmodel.ReviewHold
	to          []string // where the first moves went
	paused      bool     // the reviewer waits for a usage limit
	looks       int
	steps       int // how often somebody moved the task
	restored    int // how often an ok was asked to undo the move of a back
	afterReview func()
	at          time.Time // when each move was
	afterRead   func()    // happens right after a read of the task
	delivery.Storage
	r        Record
	authors  Authors
	unknown  bool
	started  []string // models, one per run
	ended    map[bson.ObjectID]string
	stopped  []bson.ObjectID
	status   string
	comments []string
	reviews  []*taskmodel.Review
	moves    []string
	said     map[string]bool
	again    []delivery.AutoMergeRequest
	prs      []deliverymodel.PR
	told     []string // what the owner was told
	noStart  error
	untold   map[time.Duration]func() // changes in play that no signal tells the workflow
	open     []string                 // Codex sessions that can be asked, the best first
	lost     map[string]string        // why an asked one will not answer
	asks     []string                 // the messages, one per attempt
	asked    map[bson.ObjectID]bool
	room     []string
}

func (d *desk) ReviewMissing(_ context.Context, user, key, why string, _ bool) error {
	d.told = append(d.told, user+": "+key+": "+why)
	return nil
}

func newDesk(holds string) *desk {
	return &desk{
		r: Record{
			ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Repo: "acme/shop", SHA: shaA,
			Review: tasktier.ReviewCheck, Holds: holds, State: StateRequested,
		},
		authors: Authors{Main: []string{"claude-opus-5-6"}}, ended: map[bson.ObjectID]string{}, status: taskmodel.StatusReview, said: map[string]bool{},
	}
}

func (d *desk) Get(context.Context, bson.ObjectID) (*Record, error) {
	r := d.r
	r.Attempts = append([]Attempt(nil), d.r.Attempts...)
	return &r, nil
}

func (d *desk) AddAttempt(_ context.Context, _ bson.ObjectID, n int, a *Attempt) (bool, error) {
	if d.r.State != StateRequested || d.r.Stale || n != len(d.r.Attempts) {
		return false, nil
	}
	d.r.Attempts = append(d.r.Attempts, *a)
	return true, nil
}

func (d *desk) EndAttempt(_ context.Context, _, runID bson.ObjectID, problem string) (bool, error) {
	for i := range d.r.Attempts {
		if a := &d.r.Attempts[i]; a.RunID == runID && a.Problem == "" && d.r.State == StateRequested {
			a.Problem = problem
			return true, nil
		}
	}
	return false, nil
}

func (d *desk) GiveUp(_ context.Context, _, _ bson.ObjectID, state, reason string) (bool, error) {
	if d.r.State != StateRequested {
		return false, nil
	}
	d.r.State, d.r.Reason = state, reason
	return true, nil
}

func (d *desk) Finished(context.Context, bson.ObjectID) error {
	d.r.Finished = true
	return nil
}

func (d *desk) Beside(_ context.Context, _ bson.ObjectID, v *taskmodel.Review) error {
	d.r.Verdict = v
	if v.LeftBack() {
		d.r.State = StateBack
	} else if v.Verdict == taskmodel.ReviewOK {
		d.r.State = StateOK
	}
	return nil
}

func (d *desk) Authors(context.Context, *Record) (Authors, error) {
	if d.unknown {
		return Authors{}, ErrAuthorUnknown
	}
	return d.authors, nil
}

func (d *desk) Start(_ context.Context, _ *Record, a *Attempt) error {
	if d.noStart != nil {
		return d.noStart
	}
	d.started = append(d.started, a.Model)
	return nil
}
func (d *desk) Ended(_ context.Context, _ string, id bson.ObjectID) (string, error) {
	d.looks++
	if d.paused {
		return "", ErrPaused
	}
	return d.ended[id], nil
}
func (d *desk) Stop(_ context.Context, _ string, id bson.ObjectID, _ string) error {
	d.stopped = append(d.stopped, id)
	return nil
}

func (d *desk) Reserve(_ context.Context, _ bson.ObjectID, key string) (bool, error) {
	had := d.said[key]
	d.said[key] = true
	return !had, nil
}
func (d *desk) Release(_ context.Context, _ bson.ObjectID, key string) error {
	delete(d.said, key)
	return nil
}
func (d *desk) Again(_ context.Context, r delivery.AutoMergeRequest) error {
	d.again = append(d.again, r)
	return nil
}

func (d *desk) Find(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	return &deliverymodel.Delivery{PRs: d.prs}, nil
}

type deskTasks struct{ d *desk }

func (d *desk) task() *taskmodel.Task {
	t := &taskmodel.Task{Key: "DEMO-1", ReviewHold: d.hold, Status: d.status, StatusHistory: slices.Repeat([]taskmodel.StatusChange{{ChangedAt: d.at}}, d.steps)}
	for i, to := range d.to {
		t.StatusHistory[i].To = to
	}
	return t
}

func (t deskTasks) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	seen := t.d.task()
	if t.d.afterRead != nil {
		t.d.afterRead()
	}
	return seen, nil
}

func (t deskTasks) Comment(_ context.Context, _ bson.ObjectID, body string) error {
	t.d.comments = append(t.d.comments, body)
	return nil
}

func (t deskTasks) RestoreReview(context.Context, bson.ObjectID) error {
	t.d.restored++
	return nil
}

func (t deskTasks) Review(_ context.Context, _ bson.ObjectID, rv *taskmodel.Review) error {
	t.d.reviews = append(t.d.reviews, rv)
	if t.d.afterReview != nil {
		t.d.afterReview()
	}
	return nil
}

func (t deskTasks) SendBack(_ context.Context, seen *taskmodel.Task, sha string) (bool, error) {
	if sha != t.d.r.SHA {
		return false, errors.New("the back is on another commit")
	}
	if t.d.task().MovedSince(seen) {
		return false, nil
	}
	t.d.status = taskmodel.StatusInProgress
	t.d.moves = append(t.d.moves, t.d.status)
	return true, nil
}

// settle is what the hub does with a posted verdict.
func (d *desk) settle(verdict string) {
	d.r.State, d.r.Verdict = StateBack, &taskmodel.Review{Verdict: verdict, Summary: "read it"}
	if verdict == taskmodel.ReviewOK {
		d.r.State = StateOK
	}
	at := utc.Now()
	round := d.steps
	d.r.EndedAt, d.r.Round = &at, &round
}

// handOverAgain takes the task out of review and back.
func (d *desk) handOverAgain() { d.steps += 2 }

// play runs the workflow; at makes things happen after a time.
func (d *desk) play(t *testing.T, at map[time.Duration]func()) time.Duration {
	t.Helper()
	env := temporaltest.NewEnv()
	k := &Worker{
		Reviewer: &Reviewer{Records: d, Authors: d, Runs: d},
		Effects:  &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d},
	}
	k.Codex = &Codex{Records: d, Sessions: d, Room: d, Effects: k.Effects}
	k.Register(env)
	for after, f := range at {
		env.RegisterDelayedCallback(func() {
			f()
			env.SignalWorkflow(VerdictSignal, nil)
		}, after)
	}
	for after, f := range d.untold {
		env.RegisterDelayedCallback(f, after)
	}
	from := env.Now()
	name := WorkflowName
	if d.r.Review == tasktier.ReviewCodex {
		name = CodexWorkflowName
	}
	env.ExecuteWorkflow(name, Input{TenantID: "alice", ID: d.r.ID.Hex()})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	return env.Now().Sub(from)
}
