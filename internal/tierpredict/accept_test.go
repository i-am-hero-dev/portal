package tierpredict

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

var proposal = []Part{
	{ID: "a", Title: "New button colour", Tier: "fix", Covers: "the button"},
	{ID: "b", Title: "CI cache key", Tier: "infra", Covers: "the workflow", After: []string{"a"}},
}

// proposed puts the rig into the state a split proposal leaves it in.
func (r *rig) proposed(t *testing.T) *Accepter {
	t.Helper()
	ok, err := r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateRunning}, StateProposed, bson.D{{Key: "parts", Value: proposal}})
	require.NoError(t, err)
	require.True(t, ok)
	return &Accepter{Tiers: r.p.Tiers, Tasks: r.tasks, Store: r.store, Log: zap.NewNop()}
}

// S3: the subtasks exist exactly once, however often the accept is delivered.
func TestAccept_CreatesTheSubtasksOnce(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	require.NoError(t, a.Run(r.ctx, r.in))
	require.NoError(t, a.Run(r.ctx, r.in), "the same event delivered twice")
	assert.Equal(t, 2, r.tasks.created)
	assert.Equal(t, StateAccepted, r.state(t))

	run, _ := r.store.Get(r.ctx, r.in.TaskID, r.in.Gen)
	b, _ := r.tasks.GetByID(r.ctx, run.Children["b"])
	aa, _ := r.tasks.GetByID(r.ctx, run.Children["a"])
	assert.Equal(t, "infra", b.Tier.Predicted)
	assert.Equal(t, "fix", aa.Tier.Predicted)
	require.Len(t, b.DependsOn, 1)
	assert.Equal(t, aa.ID, b.DependsOn[0], "b waits for a")
	assert.Len(t, b.Tier.History, 1, "the tier was recorded once")
}

// A crash right after a subtask was created, before anything else was
// recorded, leaves the id reserved on the run: the retry finds that task and
// makes only the missing one.
func TestAccept_ResumesAfterACrash(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	_, err := r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateProposed}, StateAccepting, nil)
	require.NoError(t, err)
	id, err := r.store.ReserveChild(r.ctx, r.in.TaskID, r.in.Gen, "a", bson.NewObjectID().Hex())
	require.NoError(t, err)
	_, err = r.tasks.Create(r.ctx, &task.CreateInput{ID: id, Title: "New button colour"})
	require.NoError(t, err)

	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 2, r.tasks.created, "one made before the crash, one after")
	assert.Equal(t, StateAccepted, r.state(t))
}

// A crash between reserving an id and creating the task: the retry creates it
// under that same id, once.
func TestAccept_RetryAfterReserveButBeforeCreate(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	_, err := r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateProposed}, StateAccepting, nil)
	require.NoError(t, err)
	id, err := r.store.ReserveChild(r.ctx, r.in.TaskID, r.in.Gen, "a", bson.NewObjectID().Hex())
	require.NoError(t, err)

	require.NoError(t, a.Run(r.ctx, r.in))
	run, _ := r.store.Get(r.ctx, r.in.TaskID, r.in.Gen)
	assert.Equal(t, id, run.Children["a"], "the reserved id is the one used")
	assert.Equal(t, 2, r.tasks.created)
}

// Two activities at once end with one task per part.
func TestAccept_TwoRunsAtOnceCreateEachPartOnce(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = a.Run(r.ctx, r.in) // a loser may report a conflict; the retry settles it
		}()
	}
	wg.Wait()
	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 2, r.tasks.created, "two parts, two tasks")
	assert.Equal(t, StateAccepted, r.state(t))
}

func TestAccept_OnlyAProposalIsAccepted(t *testing.T) {
	r := newRig(t, longText) // still running, not proposed
	a := &Accepter{Tiers: r.p.Tiers, Tasks: r.tasks, Store: r.store, Log: zap.NewNop()}
	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 0, r.tasks.created)
}

func TestAccept_ASupersededProposalCreatesNothing(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	require.NoError(t, r.store.Start(r.ctx, &Run{TaskID: r.in.TaskID, Gen: "0g2"}))
	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 0, r.tasks.created)
}

// fakeTemporal only records which workflows were started.
type fakeTemporal struct {
	client.Client
	err     error
	started []any
	delays  []time.Duration
}

//nolint:gocritic // the client.Client interface fixes this signature
func (f *fakeTemporal) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, wf any, args ...any) (client.WorkflowRun, error) {
	f.delays = append(f.delays, o.StartDelay)
	f.started = append(f.started, wf, args[0])
	return nil, f.err
}

func TestStarter_OnCreateStartsOnePrediction(t *testing.T) {
	r := newRig(t, longText)
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())
	require.NoError(t, s.OnCreate(r.ctx, r.task))
	require.Len(t, tc.started, 2)
	assert.Equal(t, PredictWorkflow, tc.started[0])
	assert.Equal(t, createDelay, tc.delays[0], "a new task is read after its scenarios and tags are saved")

	require.NoError(t, s.Predict(r.ctx, r.task))
	assert.Zero(t, tc.delays[1], "the owner's predict again starts at once")
}

func TestStarter_SubtasksOfASplitAreNotPredicted(t *testing.T) {
	r := newRig(t, longText)
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())
	require.NoError(t, s.OnCreate(WithoutPrediction(r.ctx), r.task))
	assert.Empty(t, tc.started)
}

func TestStarter_StartFailureDropsTheRun(t *testing.T) {
	r := newRig(t, longText)
	s := NewStarter(&fakeTemporal{err: errors.New("down")}, "q", r.p.Tiers, r.store, zap.NewNop())
	require.Error(t, s.Predict(r.ctx, r.task))
	run, err := r.store.Latest(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Equal(t, StateDropped, run.State)
}

func TestStarter_AnswerAcceptsOnlyTheRecommendation(t *testing.T) {
	r := newRig(t, longText)
	r.proposed(t)
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())
	q := &taskmodel.Question{ID: "Q1", Ref: RefPrefix + r.in.Gen, AnsweredWith: taskmodel.AnswerOwn}
	require.NoError(t, s.OnAnswered(r.ctx, r.task, q))
	assert.Empty(t, tc.started)
	assert.Equal(t, StateRefused, r.state(t), "an own answer refuses the proposal")

	r2 := newRig(t, longText)
	r2.proposed(t)
	s2 := NewStarter(tc, "q", r2.p.Tiers, r2.store, zap.NewNop())
	q = &taskmodel.Question{ID: "Q1", Ref: RefPrefix + r2.in.Gen, AnsweredWith: taskmodel.AnswerRecommended}
	require.NoError(t, s2.OnAnswered(r2.ctx, r2.task, q))
	require.Len(t, tc.started, 2)
	assert.Equal(t, AcceptWorkflow, tc.started[0])
}

// Answering the question of a replaced proposal does nothing, and says so.
func TestStarter_AnswerOfASupersededProposalIsRefused(t *testing.T) {
	r := newRig(t, longText)
	r.proposed(t)
	require.NoError(t, r.store.Start(r.ctx, &Run{TaskID: r.in.TaskID, Gen: "0g2"}))
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())
	q := &taskmodel.Question{ID: "Q1", Ref: RefPrefix + r.in.Gen, AnsweredWith: taskmodel.AnswerRecommended}
	require.ErrorContains(t, s.OnAnswered(r.ctx, r.task, q), "replaced by a newer prediction")
	assert.Empty(t, tc.started)
}

// The owner accepted, but starting the workflow failed. The answer is on the
// task; looking at the task again (Status) starts the same workflow, so the
// acceptance is not lost.
func TestStarter_AcceptedAnswerIsRecoveredWhenTheStartFailed(t *testing.T) {
	r := newRig(t, longText)
	r.proposed(t)
	require.NoError(t, r.store.SetQuestion(r.ctx, r.in.TaskID, r.in.Gen, "Q1"))
	at := utc.Now()
	r.tasks.mu.Lock()
	r.tasks.byID[r.in.TaskID].Questions = []taskmodel.Question{{ID: "Q1", Ref: RefPrefix + r.in.Gen, AnsweredWith: taskmodel.AnswerRecommended, AnsweredAt: &at}}
	r.tasks.mu.Unlock()

	down := &fakeTemporal{err: errors.New("down")}
	s := NewStarter(down, "q", r.p.Tiers, r.store, zap.NewNop()).WithTasks(r.tasks)
	require.Error(t, s.OnAnswered(r.ctx, r.task, &taskmodel.Question{ID: "Q1", Ref: RefPrefix + r.in.Gen, AnsweredWith: taskmodel.AnswerRecommended}))

	up := &fakeTemporal{}
	s2 := NewStarter(up, "q", r.p.Tiers, r.store, zap.NewNop()).WithTasks(r.tasks)
	_, _, err := s2.Status(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	require.Len(t, up.started, 2, "Status started the accept workflow again")
	assert.Equal(t, AcceptWorkflow, up.started[0])
}

// An own answer that was stored but never acted on refuses the proposal when
// the task is looked at.
func TestStarter_OwnAnswerIsSettledFromStatus(t *testing.T) {
	r := newRig(t, longText)
	r.proposed(t)
	require.NoError(t, r.store.SetQuestion(r.ctx, r.in.TaskID, r.in.Gen, "Q1"))
	at := utc.Now()
	r.tasks.mu.Lock()
	r.tasks.byID[r.in.TaskID].Questions = []taskmodel.Question{{ID: "Q1", Ref: RefPrefix + r.in.Gen, AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at}}
	r.tasks.mu.Unlock()
	s := NewStarter(&fakeTemporal{}, "q", r.p.Tiers, r.store, zap.NewNop()).WithTasks(r.tasks)
	_, _, err := s.Status(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Equal(t, StateRefused, r.state(t))
}

// The set lost a tier between the proposal and the accept: nothing is created
// and the run ends visibly, not half made.
func TestAccept_ASetThatChangedStopsTheSplitBeforeAnySubtask(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	mt := r.p.Tiers.(*memTiers)
	var set tasktier.Set
	for _, tr := range mt.set {
		if tr.Name != "infra" {
			set = append(set, tr)
		}
	}
	mt.set = set

	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 0, r.tasks.created)
	run, _ := r.store.Get(r.ctx, r.in.TaskID, r.in.Gen)
	assert.Equal(t, StateDropped, run.State)
	assert.Contains(t, run.Note, "tier set changed")
}
