package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/service"
	"iamhero.dev/pkg/tenant"
)

type fakePub struct {
	events []*eventmodel.Event
	err    error
}

func (p *fakePub) Publish(_ context.Context, e *eventmodel.Event) error {
	p.events = append(p.events, e)
	return p.err
}

// A stored entry is announced with its project key only, never its text; a
// failed publish does not fail the append.
func TestAppend_AnnouncesProjectKeyOnly(t *testing.T) {
	pub := &fakePub{}
	store := &fakeStore{}
	s, err := service.New(service.Config{Storage: store, Projects: visible{"HERO"}, Publisher: pub})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "t1")

	_, err = s.Append(ctx, &wal.AppendInput{ProjectKey: "HERO", Title: "secret title", Body: "secret body"})
	require.NoError(t, err)
	require.Len(t, pub.events, 1)
	assert.Equal(t, live.WALEntryTopic, pub.events[0].EventType)
	assert.JSONEq(t, `{"project":"HERO"}`, string(pub.events[0].Data))

	pub.err = errors.New("redis down")
	_, err = s.Append(ctx, &wal.AppendInput{ProjectKey: "HERO", Title: "t"})
	require.NoError(t, err, "a failed announcement does not fail the write")
	assert.Len(t, store.entries, 2)
}

func (p *fakePub) Close() error { return nil }
