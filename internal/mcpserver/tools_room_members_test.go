package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

// memberRooms is the room service of the member tool tests: it records
// joins and leaves and lists fixed members.
type memberRooms struct {
	fakeRooms
	joined  map[string]bool // "room|session"
	members []roommodel.Member
}

func (m *memberRooms) Join(_ context.Context, name, session string) error {
	if name == "#GONE" {
		return errx.NotFound("room not found")
	}
	m.joined[name+"|"+session] = true
	return nil
}

func (m *memberRooms) Leave(_ context.Context, name, session string) error {
	m.joined[name+"|"+session] = false
	return nil
}

func (m *memberRooms) Members(_ context.Context, name string) ([]roommodel.Member, error) {
	if name == "#GONE" {
		return nil, errx.NotFound("room not found")
	}
	return m.members, nil
}

func TestRoomJoinLeave(t *testing.T) {
	f := &memberRooms{joined: map[string]bool{}}
	s := roomServer(&f.fakeRooms)
	s.cfg.Rooms = f

	_, out, err := s.joinRoom(ctxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, RoomJoinOut{Room: "#HERO", Member: true}, out)
	assert.True(t, f.joined["hero|s1"])

	_, out, err = s.leaveRoom(ctxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.False(t, out.Member)
	assert.False(t, f.joined["hero|s1"])

	_, _, err = s.joinRoom(ctxOf("tok"), nil, RoomJoinIn{Room: "hero"})
	assert.Equal(t, 422, errx.HTTPStatus(err), "a session id is required")
	_, _, err = s.joinRoom(ctxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err), "an unknown session")
	_, _, err = s.joinRoom(ctxOf("tok"), nil, RoomJoinIn{Room: "#GONE", FromSessionID: "s1"})
	assert.Equal(t, 404, errx.HTTPStatus(err), "an unknown room")
}

func TestRoomMembers_View(t *testing.T) {
	f := &memberRooms{joined: map[string]bool{}, members: []roommodel.Member{
		{Session: "s1", Name: "setup work", Machine: "laptop", Why: []roommodel.Why{roommodel.WhyHeldTask, roommodel.WhyJoined}, Holds: true},
		{Session: "s2", Why: []roommodel.Why{roommodel.WhyWorkedInRepo}},
	}}
	s := roomServer(&f.fakeRooms)
	s.cfg.Rooms = f

	_, out, err := s.roomMembers(ctxOf("tok"), nil, RoomMembersIn{Room: "hero-1"})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	require.Len(t, out.Members, 2)
	assert.Equal(t, RoomMemberView{SessionID: "s1", Name: "setup work", Machine: "laptop", Why: []string{"held task", "joined"}, HoldsTask: true}, out.Members[0])
	assert.Equal(t, []string{"worked in repo"}, out.Members[1].Why)

	_, _, err = s.roomMembers(ctxOf("tok"), nil, RoomMembersIn{Room: "#GONE"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomRead_OwnerLine(t *testing.T) {
	f := &fakeRooms{lines: []roommodel.Line{{Kind: roommodel.KindRequest, Author: "owner", Text: "do it", FromOwner: true}}}
	_, out, err := roomServer(f).roomRead(ctxOf("tok"), nil, RoomReadIn{Room: "HERO"})
	require.NoError(t, err)
	assert.True(t, out.Lines[0].Owner)
}
