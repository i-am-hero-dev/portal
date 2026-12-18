package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type recordingHook struct {
	ids []bson.ObjectID
	err error
}

func (h *recordingHook) OnProjectDeleted(_ context.Context, id bson.ObjectID) error {
	h.ids = append(h.ids, id)
	return h.err
}

// A delete hook runs with the project's id; one that fails does not undo the
// delete or stop the next hook.
func TestService_Delete_RunsHooksAndSurvivesTheirFailure(t *testing.T) {
	svc := newTestService(t, &mockStorage{}, &mockPublisher{})
	failing, after := &recordingHook{err: errors.New("down")}, &recordingHook{}
	svc.AddDeleteHook(failing)
	svc.AddDeleteHook(after)

	oid := bson.NewObjectID()
	require.NoError(t, svc.Delete(tenantCtx("test-tenant"), oid.Hex()))
	assert.Equal(t, []bson.ObjectID{oid}, failing.ids)
	assert.Equal(t, []bson.ObjectID{oid}, after.ids)
}
