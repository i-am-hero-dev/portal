package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// touchOnly is a runner storage that accepts a hello and nothing else.
func touchOnly(t *testing.T) *mocks.Storage {
	t.Helper()
	m := mocks.NewStorage(t)
	m.EXPECT().Touch(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	return m
}

func TestHello_TellsTheListOnlyWhenSomethingShownChanged(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	status := func() *model.Status {
		return &model.Status{Version: "v1", Protocol: model.ProtocolVersion, FreeGB: 10, Profiles: []model.Profile{{Name: "work", Exists: true}}}
	}
	hello := func(seen time.Duration, change func(*model.Status)) []string {
		var told []string
		s := &Service{cfg: Config{Storage: touchOnly(t), Log: zap.NewNop()}, timeFn: func() time.Time { return now }}
		// What the first hello stores is what the next one is compared with.
		r := &model.Runner{ID: bson.NewObjectID(), TenantID: "team"}
		first := status()
		require.NoError(t, s.Hello(context.Background(), r, first))
		at := now.Add(-seen)
		r.LastSeenAt, r.Status = &at, *first
		s.OnListChange(func(tid string) { told = append(told, tid) })
		next := status()
		change(next)
		require.NoError(t, s.Hello(context.Background(), r, next))
		return told
	}
	half := 30 * time.Second
	require.Empty(t, hello(half, func(*model.Status) {}), "the same again")
	require.Empty(t, hello(half, func(st *model.Status) { st.FreeGB = 9 }), "the free disk alone")
	require.Equal(t, []string{"team"}, hello(half, func(st *model.Status) { st.Version = "v2" }))
	require.Equal(t, []string{"team"}, hello(half, func(st *model.Status) { st.Profiles[0].Exists = false }))
	require.Equal(t, []string{"team"}, hello(time.Hour, func(*model.Status) {}), "back online")
}

func TestHello_TellsThatARunnerIsBack(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	var back []string
	s := &Service{cfg: Config{Storage: touchOnly(t), Log: zap.NewNop()}, timeFn: func() time.Time { return now }}
	s.OnBack(func(_ context.Context, tid string) { back = append(back, tid) })
	for _, ago := range []time.Duration{30 * time.Second, time.Hour} {
		seen := now.Add(-ago)
		r := &model.Runner{ID: bson.NewObjectID(), TenantID: "team", LastSeenAt: &seen}
		require.NoError(t, s.Hello(context.Background(), r, &model.Status{Protocol: model.ProtocolVersion}))
	}
	require.Equal(t, []string{"team"}, back, "only the one that was away")
}
