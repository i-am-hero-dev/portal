package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// stubGate answers the tier question for every task the same way.
type stubGate struct {
	names  []string
	needed bool
	err    error
}

func (g stubGate) CloseNeedsPerson(context.Context, *taskmodel.Task) (names []string, needed bool, err error) {
	return g.names, g.needed, g.err
}

func gateProject(projectOID bson.ObjectID) *mockProjectStorage {
	return &mockProjectStorage{findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: projectOID, Key: "HERO", Settings: projectmodel.Settings{StatusWorkflow: &taskmodel.StatusWorkflow{
			Statuses:    []string{"todo", "in_progress", "review", "done"},
			Transitions: map[string][]string{"in_progress": {"review"}, "review": {"in_progress", "done"}},
		}}}, nil
	}}
}

func agentCtx() context.Context {
	return actor.Set(testCtx(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "worker"})
}

// S5: an agent cannot close a task whose tier asks for a person; the task
// stays in review and nothing is stored. The owner can.
func TestCloseGate_AgentCannotWriteDone(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	tk := &taskmodel.Task{ID: oid, Status: taskmodel.StatusReview, ProjectID: projectOID}
	updates := 0
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { c := *tk; return &c, nil },
		updateFn:   func(context.Context, *taskmodel.Task) error { updates++; return nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	svc.SetCloseGate(stubGate{names: []string{"contract"}, needed: true})
	done := taskmodel.StatusDone

	_, err := svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
	require.Error(t, err)
	assert.Equal(t, 403, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "contract")
	assert.Zero(t, updates, "nothing stored")

	got, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, got.Status)
	assert.Equal(t, 1, updates)
}

func TestCloseGate_NotNeededOrNoGateLetsAnAgentClose(t *testing.T) {
	for name, gate := range map[string]task.CloseGate{"not needed": stubGate{}, "no gate": nil} {
		t.Run(name, func(t *testing.T) {
			oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
			store := &mockStorage{
				findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
					return &taskmodel.Task{ID: oid, Status: taskmodel.StatusReview, ProjectID: projectOID}, nil
				},
				updateFn: func(context.Context, *taskmodel.Task) error { return nil },
			}
			svc, _ := newTestService(t, store, gateProject(projectOID))
			svc.SetCloseGate(gate)
			done := taskmodel.StatusDone
			_, err := svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
			require.NoError(t, err)
		})
	}
}

// An unreadable tier must not open the door for an agent.
func TestCloseGate_UnreadableTierRefusesAnAgent(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	store := &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: oid, Status: taskmodel.StatusReview, ProjectID: projectOID}, nil
	}}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	svc.SetCloseGate(stubGate{err: errors.New("db down")})
	done := taskmodel.StatusDone
	_, err := svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
	require.Error(t, err)
}

// S7: the last subtask is done, but the parent's tier asks for a person: it
// does not auto-complete.
func TestCloseGate_ParentWaitsForAPerson(t *testing.T) {
	parentOID, subOID, projectOID := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	parent := &taskmodel.Task{ID: parentOID, Status: taskmodel.StatusInProgress, ProjectID: projectOID}
	sub := &taskmodel.Task{ID: subOID, ParentTaskID: &parentOID, Status: taskmodel.StatusReview, ProjectID: projectOID}
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == subOID {
				return sub, nil
			}
			return parent, nil
		},
		updateFn:              func(context.Context, *taskmodel.Task) error { return nil },
		countByParentStatusFn: func(context.Context, bson.ObjectID, string) (int64, error) { return 0, nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	svc.SetCloseGate(stubGate{names: []string{"contract"}, needed: true})
	done := taskmodel.StatusDone
	_, err := svc.Update(testCtx(), subOID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, sub.Status)
	assert.Equal(t, taskmodel.StatusInProgress, parent.Status, "the parent stays open for a person")
}

type stubReview struct {
	keys      []string
	err       error
	before    int   // BeforeReview calls
	beforeErr error // BeforeReview fails
}

func (h *stubReview) BeforeReview(context.Context, *taskmodel.Task) error {
	h.before++
	return h.beforeErr
}

func (h *stubReview) OnReview(_ context.Context, t *taskmodel.Task) error {
	h.keys = append(h.keys, t.Status)
	return h.err
}

// The hook hears of a move into review once, never of another move, and its
// failure never fails the status change.
func TestReviewHook_CalledOnTheMoveToReview(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	status := taskmodel.StatusInProgress
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Status: status, ProjectID: projectOID}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error { return nil },
	}
	proj := gateProject(projectOID)
	svc, _ := newTestService(t, store, proj)
	hook := &stubReview{err: errors.New("temporal down")}
	svc.SetReviewHook(hook)

	review := taskmodel.StatusReview
	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.NoError(t, err, "a failing hook does not fail the move")
	assert.Equal(t, []string{taskmodel.StatusReview}, hook.keys)

	status = taskmodel.StatusReview // another move is no hand-over
	done := taskmodel.StatusDone
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Len(t, hook.keys, 1)
}

// An ok that replaced a back puts the task in review again: that is no hand-over.
func TestUpdate_RestoresReview(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	var stored *taskmodel.Task
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Status: taskmodel.StatusInProgress, ProjectID: projectOID, Scenarios: []taskmodel.Scenario{{ID: "S1", Tag: "test"}}}, nil
		},
		updateFn: func(_ context.Context, t *taskmodel.Task) error { stored = t; return nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	hook := &stubReview{}
	svc.SetReviewHook(hook)
	ctx := actor.Set(testCtx(), actor.Actor{ID: "review-restored", Type: actor.TypeSystem, Name: "iamhero"})
	review := taskmodel.StatusReview
	in := &task.UpdateInput{Status: &review, RestoresReview: true}

	_, err := svc.Update(ctx, oid.Hex(), in)
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, taskmodel.StatusReview, stored.Status)
	assert.True(t, stored.StatusHistory[0].Auto)
	assert.Empty(t, hook.keys, "no review is started")
}

// The hand-over is marked before the move to review is stored, so there is no
// moment when the task is in review and not yet marked; a mark that cannot be
// written refuses the move and stores nothing.
func TestReviewHook_MarksTheHandOverBeforeTheMoveIsStored(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	hook := &stubReview{}
	stored := 0
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Status: taskmodel.StatusInProgress, ProjectID: projectOID}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error {
			assert.Equal(t, 1, hook.before, "marked before the status is stored")
			stored++
			return nil
		},
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	svc.SetReviewHook(hook)
	review := taskmodel.StatusReview

	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.NoError(t, err)
	assert.Equal(t, 1, stored)

	hook.beforeErr = errors.New("mongo down")
	stored = 0
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.Error(t, err)
	assert.Zero(t, stored, "a move that could not be marked is not stored")
}

// A status store that fails after the mark leaves the task not in review: the
// retry of the same move is a hand-over again, so the hook marks it again (a
// fresh generation replaces the stale pending one) and the move is stored.
func TestReviewHook_RetryAfterTheStatusStoreFailedMarksAgain(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	hook := &stubReview{}
	fail := true
	stored := 0
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Status: taskmodel.StatusInProgress, ProjectID: projectOID}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error {
			if fail {
				return errors.New("mongo down")
			}
			stored++
			return nil
		},
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	svc.SetReviewHook(hook)
	review := taskmodel.StatusReview

	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.Error(t, err)
	assert.Equal(t, 1, hook.before, "marked before the store failed")
	assert.Empty(t, hook.keys, "no workflow is started for a move that was not stored")

	fail = false
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.NoError(t, err)
	assert.Equal(t, 2, hook.before, "the retry marks again")
	assert.Equal(t, 1, stored)
	assert.Equal(t, []string{taskmodel.StatusReview}, hook.keys, "the read is started for the stored move")
}

// A move that is refused by the hook, or whose store fails, leaves no audit
// entry: the entry is written only after the task was stored.
func TestReviewHook_NoAuditEntryForAMoveThatDidNotHappen(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	hook := &stubReview{beforeErr: errors.New("tier store down")}
	updateErr := error(nil)
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Status: taskmodel.StatusInProgress, ProjectID: projectOID}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error { return updateErr },
	}
	svc, _, audits := newTestServiceWithAudit(t, store, gateProject(projectOID))
	svc.SetReviewHook(hook)
	review := taskmodel.StatusReview

	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.Error(t, err)
	assert.Empty(t, audits.entries, "refused by the hook")

	hook.beforeErr, updateErr = nil, errors.New("mongo down")
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.Error(t, err)
	assert.Empty(t, audits.entries, "the store failed")

	updateErr = nil
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.NoError(t, err)
	assert.Len(t, audits.entries, 1, "written once the task is stored")
}
