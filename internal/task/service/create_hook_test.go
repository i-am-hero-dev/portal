package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type stubCreate struct {
	keys []string
	err  error
}

func (h *stubCreate) OnCreate(_ context.Context, t *taskmodel.Task) error {
	h.keys = append(h.keys, t.Key)
	return h.err
}

// The create hook hears of a new task once; editing the description does not
// tell it again (the content hook is the one for edits), and a failing hook
// never fails the creation.
func TestCreateHook_CalledOnCreateNotOnEdit(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, ProjectID: projectOID, Status: taskmodel.StatusTodo, Title: "x"}, nil
		},
		createFn:     func(context.Context, *taskmodel.Task) error { return nil },
		updateFn:     func(context.Context, *taskmodel.Task) error { return nil },
		nextNumberFn: func(context.Context, bson.ObjectID) (int64, error) { return 7, nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	hook := &stubCreate{err: errors.New("temporal down")}
	svc.SetCreateHook(hook)

	created, err := svc.Create(testCtx(), &task.CreateInput{ProjectID: projectOID.Hex(), Title: "Change the button colour"})
	require.NoError(t, err, "a failing hook does not fail the creation")
	assert.Equal(t, []string{created.Key}, hook.keys)

	desc := "A longer description of the work."
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Description: &desc})
	require.NoError(t, err)
	assert.Len(t, hook.keys, 1, "an edit does not call the create hook again")
}

type stubContent struct{ keys []string }

func (h *stubContent) OnContentChanged(_ context.Context, t *taskmodel.Task) error {
	h.keys = append(h.keys, t.Key)
	return errors.New("temporal down")
}

// A changed description tells the content hook, an unchanged one does not, and
// a failing hook never fails the edit.
func TestContentHook_CalledOnlyWhenTheDescriptionChanges(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, ProjectID: projectOID, Key: "DEMO-1", Status: taskmodel.StatusTodo, Title: "x", Description: "old text"}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	hook := &stubContent{}
	svc.SetContentHook(hook)

	same := "old text"
	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Description: &same})
	require.NoError(t, err)
	assert.Empty(t, hook.keys, "the same text is not a change")

	changed := "new text with the scenarios folded in"
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Description: &changed})
	require.NoError(t, err, "a failing hook does not fail the edit")
	assert.Equal(t, []string{"DEMO-1"}, hook.keys)
}

// Changed scenarios tell the content hook; an unchanged list does not.
func TestContentHook_CalledWhenScenariosChange(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
	svc, _ := newScenarioFixture(t, tk)
	hook := &stubContent{}
	svc.SetContentHook(hook)

	_, err := svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}})
	require.NoError(t, err)
	assert.Equal(t, []string{"DEMO-2"}, hook.keys)

	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenA}})
	require.NoError(t, err)
	assert.Len(t, hook.keys, 1, "nothing changed, nothing to read again")
}
