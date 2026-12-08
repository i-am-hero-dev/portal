package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
)

// LivenessFor uses the injected clock, groups sessions by task and leaves
// out tasks without a bound session.
func TestService_LivenessFor_ClockAndGrouping(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	a, b, none := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	store := newMemStore()
	add := func(sid string, task bson.ObjectID, age time.Duration) {
		id := task
		store.sessions[sid] = &model.Session{SessionID: sid, TaskID: &id, LastEventAt: now.Add(-age), LastTool: "Bash"}
	}
	add("s1", a, 20*time.Minute)
	add("s2", a, 2*time.Hour)
	add("s3", b, 14*time.Minute)

	clock := now
	svc, err := service.New(service.Config{Storage: store, Tasks: areaTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return clock }})
	require.NoError(t, err)

	got, err := svc.LivenessFor(context.Background(), []bson.ObjectID{a, b, none})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, model.LivenessPaused, got[a].State)
	assert.Equal(t, 2, got[a].Sessions)
	assert.Equal(t, model.LivenessActive, got[b].State)

	// One minute later the 14-minute-old session crosses the 15 minute line.
	clock = now.Add(time.Minute)
	got, err = svc.LivenessFor(context.Background(), []bson.ObjectID{b})
	require.NoError(t, err)
	assert.Equal(t, model.LivenessPaused, got[b].State)

	got, err = svc.LivenessFor(context.Background(), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}
