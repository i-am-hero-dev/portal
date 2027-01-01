package handlers_test

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// taskRefs answers for the tasks in byKey; an unknown key has no answer.
func taskRefs(t *testing.T, byKey map[string]taskmodel.Task) *handlermocks.TaskKeys {
	t.Helper()
	m := handlermocks.NewTaskKeys(t)
	m.EXPECT().TaskStatesByRefs(anything, anything).
		RunAndReturn(func(_ context.Context, keys []string) (map[string]*taskmodel.Task, error) {
			out := make(map[string]*taskmodel.Task, len(keys))
			for _, key := range keys {
				if st, ok := byKey[key]; ok {
					st.Key = key
					out[key] = &st
				}
			}
			return out, nil
		}).Maybe()
	return m
}

// keyStates is taskRefs of tasks with these statuses, and no review that ended.
func keyStates(t *testing.T, status map[string]string) *handlermocks.TaskKeys {
	t.Helper()
	byKey := map[string]taskmodel.Task{}
	for key, st := range status {
		byKey[key] = taskmodel.Task{Status: st}
	}
	m := taskRefs(t, byKey)
	m.EXPECT().EndedReviews(anything, anything).Return(nil, nil).Maybe()
	return m
}

// keyIDs is taskRefs of tasks in progress with these ids, and no review that ended.
func keyIDs(t *testing.T, ids map[string]bson.ObjectID) *handlermocks.TaskKeys {
	t.Helper()
	byKey := map[string]taskmodel.Task{}
	for key, id := range ids {
		byKey[key] = taskmodel.Task{ID: id, Status: "in_progress"}
	}
	m := taskRefs(t, byKey)
	m.EXPECT().EndedReviews(anything, anything).Return(nil, nil).Maybe()
	return m
}

// prStates answers by task id with what state says at the time of the call.
func prStates(t *testing.T, state map[string]string) *handlermocks.TaskPRStates {
	t.Helper()
	m := handlermocks.NewTaskPRStates(t)
	m.EXPECT().PRStates(anything, anything).
		RunAndReturn(func(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]handlers.TaskPRState, error) {
			states := make(map[bson.ObjectID]handlers.TaskPRState, len(ids))
			for _, id := range ids {
				switch state[id.Hex()] {
				case "merged":
					states[id] = handlers.TaskPRState{Merged: mergedOne}
				case "closed":
					states[id] = handlers.TaskPRState{Closed: true}
				}
			}
			return states, nil
		}).Maybe()
	return m
}
