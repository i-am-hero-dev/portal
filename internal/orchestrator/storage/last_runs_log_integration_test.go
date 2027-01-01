//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
)

// The state of the orchestrator reads its last run often: the log is left out.
func TestLastRun_ReadsNoLog(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	r.logged(store, bson.NewObjectID(), r.now, model.RoleOrchestrator, model.NewLog([]model.Reason{{Kind: model.EventHeartbeat}}))
	last, err := store.LastRun(r.ctx, r.project, model.RoleOrchestrator)
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Nil(t, last.Log)
}
