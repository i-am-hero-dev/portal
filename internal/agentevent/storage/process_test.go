//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestApplySession_KeepsWhereItRuns(t *testing.T) {
	_, ses := stallDB(t, "test_session_process")
	store := storage.NewMongoStorage(ses)
	ctx := tenant.Set(context.Background(), "u1")
	at := utc.Now().Truncate(time.Millisecond)
	p := &model.Process{PID: 40, TTY: "ttys011", App: "acmeterm", Parent: "herdr-core", Herdr: "t7"}
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", Process: p, At: at}))
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", At: at.Add(time.Second)}))
	got, err := store.FindSession(ctx, "s1")
	require.NoError(t, err)
	assert.Equal(t, p, got.Process, "an event that does not say keeps what is known")
}
