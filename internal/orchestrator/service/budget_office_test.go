package service_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/notice"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/thought"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/temporaltest"
)

var errAway = errors.New("the database is away")

// office is a project in a pause with the workflow and the clock of production.
// What fails names the step of a notice that does not work.
type office struct {
	*world
	env   *testsuite.TestWorkflowEnvironment
	fails string
	reads int                      // of the settings in this look
	ids   []bson.ObjectID          // of all notes ever written
	inbox []string                 // the notes that are there
	days  map[time.Time]*model.Day // what Facts.Day reads, by the day that is asked
}

const (
	failRead   = "the settings are not read again"
	failInsert = "the note is not written"
	failAnswer = "the note is written, but the answer is lost"
	failMark   = "the note is written, but not that it is"
)

// spendsOn states what Facts.Day reads of the day of at: the work and the reviews, spent just now.
func (o *office) spendsOn(at time.Time, work, reviews float64) {
	day := &model.Day{}
	day.Work.USD, day.Work.Recent, day.Reviews.USD, day.Reviews.Recent = work, work, reviews, reviews
	o.days[at.UTC().Truncate(24*time.Hour)] = day
}

func (o *office) spends(work, reviews float64) { o.spendsOn(o.env.Now(), work, reviews) }

func (o *office) facts() {
	facts, a := o.cfg.Facts.(*mocks.RunFacts), mock.Anything
	facts.EXPECT().Day(a, a, a, a, a, a).Unset()
	facts.EXPECT().Day(a, a, a, a, a, a).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, _ []model.Run, _ []*runnermodel.Run, day, _ time.Time) (*model.Day, error) {
			if stated := o.days[day]; stated != nil {
				out := *stated
				return &out, nil
			}
			return &model.Day{}, nil
		}).Maybe()
}

// store answers like the one of the world, but for the step that fails.
func (o *office) store() *mocks.Store {
	a := mock.Anything
	store := mocks.NewStore(o.t)
	store.EXPECT().Get(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Settings, error) {
		if o.reads++; o.fails == failRead && o.reads > 1 {
			return nil, errAway
		}
		out := o.set
		return &out, nil
	}).Maybe()
	store.EXPECT().MarkTold(a, a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, model.Notice, string, time.Time) error {
		if o.fails == failMark {
			return errAway
		}
		return nil
	}).Maybe()
	o.settingsStore(store)
	o.runStore(store)
	return store
}

// create is the inbox: a note has its id once, also after it was removed.
func (o *office) create(_ context.Context, in *thought.CreateInput) (*thoughtmodel.Thought, error) {
	if o.fails == failInsert {
		return nil, errAway
	}
	if slices.Contains(o.ids, in.ID) {
		return nil, thought.ErrThoughtExists
	}
	o.ids, o.inbox = append(o.ids, in.ID), append(o.inbox, in.Content)
	if o.fails == failAnswer {
		return nil, errAway
	}
	return &thoughtmodel.Thought{ID: in.ID}, nil
}

// newOffice opens at a time of today with a limit of 30 USD for the work and 20 USD
// for the reviews.
func newOffice(t *testing.T, opens time.Duration) *office {
	o := &office{world: newWorld(t), env: temporaltest.NewEnv(), days: map[time.Time]*model.Day{}}
	o.env.SetStartTime(noon().Add(opens - 12*time.Hour))
	inbox := thoughtmocks.NewService(t)
	inbox.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(o.create).Maybe()
	o.runners() // never asked in a pause
	o.clock = func() time.Time { return o.env.Now() }
	o.cfg.Store = o.store()
	o.cfg.Notify = &notice.Budgets{Inbox: inbox, BaseURL: "https://hub.example", Log: zap.NewNop()}
	o.cfg.Wake = func(_ context.Context, _ bson.ObjectID, unsent []orchestrator.BudgetNotice) {
		if len(unsent) > 0 {
			o.env.SignalWorkflow(orchtemporal.Signal, orchtemporal.News{Unsent: unsent})
		}
	}
	o.facts()
	o.build()
	o.limits(30, new(20.0))
	o.set.Paused = true
	o.set.LimitSince = map[model.Notice]time.Time{}
	for _, n := range []model.Notice{model.NoticeNear, model.NoticeStopped, model.NoticeReviewsNear, model.NoticeReviewsStopped} {
		o.set.LimitSince[n] = o.now()
	}
	return o
}

// looks runs the workflow to its end. before is called ahead of each look, the first
// one is 1, and may change the world.
func (o *office) looks(before func(look int)) {
	n, look := 0, orchtemporal.Activity{Waker: o.svc, Now: func() time.Time { return o.env.Now() }}
	o.env.RegisterWorkflowWithOptions(orchtemporal.Workflow, workflow.RegisterOptions{Name: orchtemporal.WorkflowName})
	o.env.RegisterActivityWithOptions(func(ctx context.Context, in orchtemporal.Input) (orchtemporal.Next, error) {
		n++
		before(n)
		o.reads = 0
		return look.Look(ctx, in)
	}, activity.RegisterOptions{Name: orchtemporal.ActivityName})
	o.env.ExecuteWorkflow(orchtemporal.WorkflowName, orchtemporal.Input{TenantID: "alice", ProjectID: o.project.Hex()})
	require.True(o.t, o.env.IsWorkflowCompleted())
	require.NoError(o.t, o.env.GetWorkflowError())
}

// notes are the ones of the budgets in the inbox, without the name of the project.
func (o *office) notes() []string {
	out := make([]string, len(o.inbox))
	for i, content := range o.inbox {
		out[i] = strings.TrimPrefix(content, "DEMO: ")
	}
	return out
}

const (
	workNear, workStopped       = "81% of the day budget of the orchestrator is used", "orchestrator stopped, the day budget is used up"
	reviewsNear, reviewsStopped = "92% of the day budget of the reviews is used", "reviews stopped, the day budget is used up"
)

// wantNotes: exactly one note starts with each heading, and there are no others.
func (o *office) wantNotes(headings ...string) map[string]string {
	o.t.Helper()
	notes, out := o.notes(), map[string]string{}
	for _, n := range notes {
		head, body, _ := strings.Cut(n, "\n")
		out[head] = body
	}
	require.Len(o.t, notes, len(headings), notes)
	for _, h := range headings {
		require.Contains(o.t, out, h)
	}
	return out
}
