package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// fakePeople is a fixed member list.
type fakePeople []task.Person

func (f fakePeople) Members(context.Context) ([]task.Person, error) { return f, nil }

var members = fakePeople{{ID: "u-alice", Name: "Alice"}, {ID: "u-bob", Name: "Bob"}, {ID: "u-bob2", Name: "bob"}}

func updatableTask(t *testing.T) (svc *TaskService, id string) {
	t.Helper()
	oid := bson.NewObjectID()
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Title: "Existing"}, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ = newTestService(t, taskStore, &mockProjectStorage{})
	svc.SetPeople(members)
	return svc, oid.Hex()
}

func TestTaskService_Update_AssigneeMustBeMember(t *testing.T) {
	svc, id := updatableTask(t)
	stranger := "u-mallory"
	_, err := svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &stranger})
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err), "a non-member is a validation error")
	assert.Contains(t, err.Error(), "Alice", "the refusal lists the members so the caller can correct itself")
}

func TestTaskService_Update_AssigneeByIDNameAndClear(t *testing.T) {
	svc, id := updatableTask(t)

	byID := "u-alice"
	got, err := svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &byID})
	require.NoError(t, err)
	require.NotNil(t, got.AssigneeID)
	assert.Equal(t, "u-alice", *got.AssigneeID)

	byName := "ALICE"
	got, err = svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &byName})
	require.NoError(t, err)
	assert.Equal(t, "u-alice", *got.AssigneeID, "a name is matched case-insensitively and stored as the id")

	empty := ""
	got, err = svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &empty})
	require.NoError(t, err)
	assert.Nil(t, got.AssigneeID, "an empty value unassigns")
}

func TestTaskService_Update_AssigneeNameShared(t *testing.T) {
	svc, id := updatableTask(t)
	name := "bob"
	_, err := svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &name})
	require.Error(t, err, "two members called Bob: the name is not enough")
	assert.Equal(t, 422, errx.HTTPStatus(err))

	byID := "u-bob2"
	got, err := svc.Update(testCtx(), id, &task.UpdateInput{AssigneeID: &byID})
	require.NoError(t, err)
	assert.Equal(t, "u-bob2", *got.AssigneeID)
}

func TestTaskService_Create_AssigneeMustBeMember(t *testing.T) {
	projStore, taskStore, projectOID := newProjectAndTaskStores(t)
	svc, _ := newTestService(t, taskStore, projStore)
	svc.SetPeople(members)

	_, err := svc.Create(testCtx(), &task.CreateInput{ProjectID: projectOID.Hex(), Title: "x", AssigneeID: "u-mallory"})
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))

	got, err := svc.Create(testCtx(), &task.CreateInput{ProjectID: projectOID.Hex(), Title: "x", AssigneeID: "alice"})
	require.NoError(t, err)
	assert.Equal(t, "u-alice", *got.AssigneeID)
}
