package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/room"
)

type fakePublisher struct {
	got []*evmodel.Event
	err error
}

func (f *fakePublisher) Publish(_ context.Context, e *evmodel.Event) error {
	f.got = append(f.got, e)
	return f.err
}
func (f *fakePublisher) Close() error { return nil }

// A stored line is announced with the room name only, never its text, for
// both agent and owner lines.
func TestService_Announce_RoomNameOnly(t *testing.T) {
	e := notifyEnv(t)
	pub := &fakePublisher{}
	e.svc.cfg.Publisher = pub
	e.say(t, "#hero-1", "secret-text", "", "")
	_, _, err := e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "HERO", Text: "also secret"})
	require.NoError(t, err)

	require.Len(t, pub.got, 2)
	for i, want := range []string{"HERO-1", "HERO"} {
		assert.Equal(t, live.RoomLineTopic, pub.got[i].EventType)
		assert.Equal(t, "t1", pub.got[i].TenantID)
		var p map[string]string
		require.NoError(t, json.Unmarshal(pub.got[i].Data, &p))
		assert.Equal(t, map[string]string{"room": want}, p)
	}
}

// A failed publish never fails the post: the line is stored.
func TestService_Announce_FailureKeepsTheLine(t *testing.T) {
	e := notifyEnv(t)
	e.svc.cfg.Publisher = &fakePublisher{err: errors.New("redis down")}
	e.say(t, "HERO", "kept", "", "")
	assert.Len(t, e.store.lines, 1)
}
