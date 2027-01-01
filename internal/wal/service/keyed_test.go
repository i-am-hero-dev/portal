package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/service"
	"iamhero.dev/pkg/tenant"
)

// A repeated append gets the stored entry, whatever it says itself, and only the first
// one is announced. Entries without a key are all kept.
func TestAppend_AKeyIsStoredOnce(t *testing.T) {
	pub, store := &fakePub{}, &fakeStore{}
	s, err := service.New(service.Config{Storage: store, Projects: visible{"DEMO"}, Publisher: pub})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "t1")
	first, err := s.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "one", Body: "first", Key: "k"})
	require.NoError(t, err)
	again, err := s.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "two", Body: "second", Key: "k"})
	require.NoError(t, err)
	assert.Equal(t, first, again)
	assert.Len(t, store.entries, 1)
	assert.Len(t, pub.events, 1)

	for range 2 {
		_, err = s.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "same"})
		require.NoError(t, err)
	}
	assert.Len(t, store.entries, 3)
	assert.Len(t, pub.events, 3)
}

// The caller must not take its own text, which nobody stored, for the entry.
func TestAppend_TheWinnerIsGone(t *testing.T) {
	pub := &fakePub{}
	s, err := service.New(service.Config{Storage: &fakeStore{taken: true}, Projects: visible{"DEMO"}, Publisher: pub})
	require.NoError(t, err)
	e, err := s.Append(tenant.Set(context.Background(), "t1"), &wal.AppendInput{ProjectKey: "DEMO", Title: "one", Key: "k"})
	require.ErrorIs(t, err, errGone)
	assert.Nil(t, e)
	assert.Empty(t, pub.events)
}
