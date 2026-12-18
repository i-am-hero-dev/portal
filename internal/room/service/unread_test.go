package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room"
)

// A session that has read more than 100 quiet rooms still sees news in a room
// that sorts after all of them.
func TestService_Unread_NewsAfter100QuietRooms(t *testing.T) {
	store := newMemStore()
	names := make([]string, 0, 101)
	for i := 1; i <= 101; i++ {
		names = append(names, fmt.Sprintf("HERO-%d", i))
	}
	svc := newSvc(t, store, names...)
	for _, r := range names {
		post(t, svc, r, "old", "other")
		_, err := svc.Read(ctx1, &room.ReadInput{Room: r, Session: "s1"})
		require.NoError(t, err)
	}
	post(t, svc, "HERO-99", "new", "other") // "HERO-99" sorts last of the 101
	got, err := svc.Unread(ctx1, "s1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "HERO-99", got[0].Room)
}
