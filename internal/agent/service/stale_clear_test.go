package service

// stale_clear_test.go — unit tests for ClearStaleFlag.

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestClearStaleFlag_HappyPath(t *testing.T) {
	taskID := bson.NewObjectID()
	cleared := false

	taskStorage := &mockStaleTaskStorage{
		clearStaleFn: func(_ context.Context, id bson.ObjectID) error {
			assert.Equal(t, taskID, id)
			cleared = true
			return nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	err := svc.ClearStaleFlag(context.Background(), taskID.Hex())
	require.NoError(t, err)
	assert.True(t, cleared, "ClearStale must be called on storage")
}

func TestClearStaleFlag_InvalidID_ReturnsError(t *testing.T) {
	svc, _, _ := newTestStaleSvc(&mockStaleTaskStorage{}, &mockStaleProjectStorage{})
	err := svc.ClearStaleFlag(context.Background(), "not-a-valid-id")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid task ID")
}

func TestClearStaleFlag_StorageError_Propagates(t *testing.T) {
	taskID := bson.NewObjectID()
	taskStorage := &mockStaleTaskStorage{
		clearStaleFn: func(_ context.Context, _ bson.ObjectID) error {
			return fmt.Errorf("db timeout")
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	err := svc.ClearStaleFlag(context.Background(), taskID.Hex())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "clear stale flag")
}
