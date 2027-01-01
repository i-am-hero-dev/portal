package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// created runs Create against a project with the given PRD, as the given
// actor, and returns the stored task.
func created(t *testing.T, gateOn bool, prd string, who actor.Type, in *task.CreateInput) *taskmodel.Task {
	t.Helper()
	projectOID := bson.NewObjectID()
	var stored *taskmodel.Task
	store := &mockStorage{
		nextNumberFn: func(context.Context, bson.ObjectID) (int64, error) { return 1, nil },
		createFn: func(_ context.Context, tk *taskmodel.Task) error {
			tk.ID = bson.NewObjectID()
			stored = tk
			return nil
		},
	}
	proj := &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: projectOID, Key: "HERO", PRD: prd}, nil
	}}
	svc, _ := newTestService(t, store, proj)
	svc.SetReviewGate(gateOn)
	in.ProjectID, in.Title = projectOID.Hex(), "A task"
	ctx := actor.Set(testCtx(), actor.Actor{ID: "x", Type: who, Name: "x"})
	_, err := svc.Create(ctx, in)
	require.NoError(t, err)
	return stored
}

// An agent's task in a project with a PRD waits for the review; nobody else's
// does, and with the gate off nothing is ever marked.
func TestCreate_ReviewMarkOnlyForAnAgentInAProjectWithAPRD(t *testing.T) {
	cases := []struct {
		name   string
		gateOn bool
		prd    string
		who    actor.Type
		want   string // "" = no review
	}{
		{"agent, PRD, gate on", true, "why we exist", actor.TypeAgent, taskmodel.PRDReviewPending},
		{"gate off", false, "why we exist", actor.TypeAgent, ""},
		{"no PRD", true, "  ", actor.TypeAgent, ""},
		{"the owner", true, "why we exist", actor.TypeUser, ""},
		{"the system", true, "why we exist", actor.TypeSystem, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := created(t, c.gateOn, c.prd, c.who, &task.CreateInput{})
			if c.want == "" {
				assert.Nil(t, got.PRDReview)
				return
			}
			require.NotNil(t, got.PRDReview)
			assert.Equal(t, c.want, got.PRDReview.State)
			assert.NotEmpty(t, got.PRDReview.Gen)
		})
	}
}

// An agent that quotes the owner's request is still reviewed: the hub cannot
// prove the owner's words, so the quote is only kept as the agent's claim. For
// the owner's own task the quote is ignored.
func TestCreate_AMadeUpOwnerAskedDoesNotSkipTheReview(t *testing.T) {
	got := created(t, true, "why we exist", actor.TypeAgent, &task.CreateInput{OwnerAsked: " build the render step "})
	require.NotNil(t, got.PRDReview)
	assert.Equal(t, taskmodel.PRDReviewPending, got.PRDReview.State)
	assert.Equal(t, "build the render step", got.PRDReview.OwnerAsked)
	assert.True(t, got.PRDReview.Awaiting(utc.Now()), "the task stays locked until the verdict")

	own := created(t, true, "why we exist", actor.TypeUser, &task.CreateInput{OwnerAsked: "x"})
	assert.Nil(t, own.PRDReview)
}

// An agent cannot move a task out of its status while the review is pending,
// whatever tool it uses: the refusal is in Update, which every status change
// passes. The owner and the system are not stopped, and after the verdict (or
// the deadline) the agent can move it.
func TestUpdate_AgentCannotMoveAPendingTask(t *testing.T) {
	id := bson.NewObjectID()
	review := &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: utc.Now()}
	updates := 0
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "HERO-1", Status: taskmodel.StatusTodo, ProjectID: bson.NewObjectID(), PRDReview: review}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error { updates++; return nil },
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{Key: "HERO"}, nil // no workflow set: the default one
	}})
	inProgress := taskmodel.StatusInProgress
	agent := actor.Set(testCtx(), actor.Actor{ID: "token", Type: actor.TypeAgent, Name: "MCP"})

	_, err := svc.Update(agent, id.Hex(), &task.UpdateInput{Status: &inProgress})
	require.ErrorIs(t, err, task.ErrAwaitingReview)
	assert.Zero(t, updates, "nothing was written")

	todo := taskmodel.StatusTodo
	_, err = svc.Update(agent, id.Hex(), &task.UpdateInput{Status: &todo})
	assert.NotErrorIs(t, err, task.ErrAwaitingReview, "no move, no refusal")

	review.State = taskmodel.PRDReviewFits
	_, err = svc.Update(agent, id.Hex(), &task.UpdateInput{Status: &inProgress})
	assert.NotErrorIs(t, err, task.ErrAwaitingReview, "a verdict unlocks it")

	review.State, review.At = taskmodel.PRDReviewPending, utc.Now()
	owner := actor.Set(testCtx(), actor.Actor{ID: "u", Type: actor.TypeUser, Name: "owner"})
	_, err = svc.Update(owner, id.Hex(), &task.UpdateInput{Status: &inProgress})
	assert.NotErrorIs(t, err, task.ErrAwaitingReview, "the owner is not stopped")
}

// A task awaiting review cannot be claimed; after the deadline, or with a
// verdict in, it can.
func TestClaim_RefusedWhileAwaitingReview(t *testing.T) {
	id := bson.NewObjectID()
	review := &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: utc.Now()}
	claims := 0
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "HERO-1", PRDReview: review}, nil
		},
		setClaimFn: func(context.Context, bson.ObjectID, *taskmodel.Claim, time.Time) (bool, error) {
			claims++
			return true, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	ctx := actor.Set(testCtx(), actor.Actor{ID: "token", Type: actor.TypeAgent, Name: "MCP"})

	_, err := svc.Claim(ctx, id.Hex(), time.Hour)
	require.ErrorIs(t, err, task.ErrAwaitingReview)
	assert.Zero(t, claims)

	review.State = taskmodel.PRDReviewFits
	_, err = svc.Claim(ctx, id.Hex(), time.Hour)
	require.NoError(t, err, "a verdict unlocks it")

	review.State, review.At = taskmodel.PRDReviewPending, utc.Now().Add(-taskmodel.PRDReviewDeadline-time.Minute)
	_, err = svc.Claim(ctx, id.Hex(), time.Hour)
	require.NoError(t, err, "a review that never ended stops locking after its deadline")
	assert.Equal(t, 2, claims)
}

type countHook struct {
	n   int
	err error
}

func (h *countHook) OnCreate(context.Context, *taskmodel.Task) error { h.n++; return h.err }

// The tier prediction and the PRD review both hook task creation: both run,
// and one failing does not stop the other.
func TestAddCreateHook_RunsEveryHookEvenWhenOneFails(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	first, second := &countHook{err: errors.New("down")}, &countHook{}
	svc.AddCreateHook(first)
	svc.AddCreateHook(second)
	err := svc.createHook.OnCreate(testCtx(), &taskmodel.Task{})
	require.Error(t, err)
	assert.Equal(t, 1, first.n)
	assert.Equal(t, 1, second.n)
}
