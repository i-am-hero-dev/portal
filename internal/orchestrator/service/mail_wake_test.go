package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// mailRig is an orchestrator that is on, with one message and the runs that read it so far.
type mailRig struct {
	svc     *Service
	set     *model.Settings
	now     time.Time
	runs    []model.Run // the newest first
	handled []bson.ObjectID
	prompts []string
	stopped bool   // the handled runs never exited well
	onRead  func() // runs while the events are read
}

func newMailRig(t *testing.T, sent time.Time, letters ...string) *mailRig {
	if len(letters) == 0 {
		letters = []string{"please look"}
	}
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	project := bson.NewObjectID()
	r := &mailRig{now: now, set: &model.Settings{ProjectID: project, On: true, Goal: "DEMO-1", OwnerID: "alice", Heartbeat: 60, DailyUSD: 10, OnAt: now.Add(-24 * time.Hour)}}
	store, events, facts := mocks.NewStore(t), mocks.NewEvents(t), mocks.NewRunFacts(t)
	tasks, own := svcmocks.NewTasks(t), svcmocks.NewOwnRuns(t)

	store.EXPECT().Get(mock.Anything, project).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Settings, error) {
		set := *r.set // a later read sees a later change, what was read before does not
		return &set, nil
	}).Maybe()
	store.EXPECT().Carriers(mock.Anything, project, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID, []bson.ObjectID) ([]model.Run, error) { return r.runs, nil }).Maybe()
	store.EXPECT().OwnRuns(mock.Anything, project, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID, time.Time, time.Time, int) ([]model.Run, error) {
			return r.runs, nil
		})
	events.EXPECT().Finished(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, []bson.ObjectID) ([]bson.ObjectID, error) {
			if r.stopped {
				return nil, nil // its runs were cancelled: handled for their events, not finished
			}
			return r.handled, nil
		}).Maybe()
	events.EXPECT().Handled(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, []bson.ObjectID) ([]bson.ObjectID, error) { return r.handled, nil }).Maybe()
	events.EXPECT().Between(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
		if !sent.Before(q.Until) {
			return nil, nil
		}
		out := []model.Event{}
		for i, text := range letters {
			if at := sent.Add(time.Duration(i) * time.Millisecond); !at.Before(q.LettersSince) {
				out = append(out, message(i+1, at, text))
			}
		}
		if r.onRead != nil {
			r.onRead()
		}
		return out, nil
	}).Maybe()
	// Only what a start or a quiet look reads besides.
	store.EXPECT().SetChecked(mock.Anything, project, mock.Anything, mock.Anything).Return(nil).Maybe()
	events.EXPECT().NextDue(mock.Anything, project, mock.Anything).Return(time.Time{}, nil).Maybe()
	events.EXPECT().Stuck(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Moves(mock.Anything, project, mock.Anything, mock.Anything).Return(&orchestrator.Moves{}, nil).Maybe()
	events.EXPECT().Nobody(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Told(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	facts.EXPECT().ReviewsAll(mock.Anything, project).Return(true, nil).Maybe()
	facts.EXPECT().Reviews(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	facts.EXPECT().Day(mock.Anything, project, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(&model.Day{}, nil).Maybe()
	store.EXPECT().LastRun(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().Runs(mock.Anything, project, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().LastState(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().AddRun(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, run *model.Run) error {
		r.runs = append([]model.Run{*run}, r.runs...)
		return nil
	}).Maybe()
	tasks.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(&taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: project}, nil).Maybe()
	own.EXPECT().Ready(mock.Anything, project).Return(nil).Maybe()
	own.EXPECT().StartOrchestrator(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.OrchestratorStart) error {
		r.prompts = append(r.prompts, in.Prompt)
		return nil
	}).Maybe()

	var err error
	r.svc, err = New(&Config{Store: store, Facts: facts, Events: events, Tasks: tasks, Sessions: svcmocks.NewSessions(t), Own: own,
		Logger: zap.NewNop(), Now: func() time.Time { return r.now }})
	require.NoError(t, err)
	return r
}

// look is one look with no run live.
func (r *mailRig) look(t *testing.T) Next {
	set := *r.set
	next, err := r.svc.startOnEvents(tenant.Set(context.Background(), "alice"), &orchestrator.State{Settings: &set, At: r.now}, r.now)
	require.NoError(t, err)
	return next
}

func TestWake_AMessageDuringARunIsTheNextTurn(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	sent := now.Add(-time.Minute)
	r := newMailRig(t, sent)
	before := model.Run{RunID: bson.NewObjectID(), At: now.Add(-10 * time.Minute), Through: sent.Add(-time.Second)} // read before it was sent
	r.runs, r.handled = []model.Run{before}, []bson.ObjectID{before.RunID}

	r.look(t)
	require.Len(t, r.prompts, 1)
	assert.Contains(t, r.prompts[0], "session d1 sent you message")
	assert.Contains(t, r.prompts[0], `"text":"please look"`)

	// That run ended before its turn did: the message is told again, after a wait.
	assert.Equal(t, r.now.Add(firstRetry), r.look(t).At)
	require.Len(t, r.prompts, 1)
	r.now = r.now.Add(firstRetry)
	r.look(t)
	require.Len(t, r.prompts, 2)
	assert.Contains(t, r.prompts[1], `"text":"please look"`)

	// This one finished: it is not told a third time.
	r.handled = []bson.ObjectID{r.runs[0].RunID}
	r.now = r.now.Add(time.Minute)
	r.look(t)
	assert.Len(t, r.prompts, 2)
}
