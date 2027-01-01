package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stretchr/testify/mock"
	roommocks "iamhero.dev/internal/room/mocks"
	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

func TestRoomJoinLeave(t *testing.T) {
	f := roommocks.NewService(t)
	f.EXPECT().Join(mock.Anything, "hero", "s1").Return(nil).Once()
	f.EXPECT().Leave(mock.Anything, "hero", "s1").Return(nil).Once()
	s := roomsServer(t, f)

	_, out, err := s.joinRoom(CtxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, RoomJoinOut{Room: "#HERO", Member: true}, out)

	_, out, err = s.leaveRoom(CtxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.False(t, out.Member)

	_, _, err = s.joinRoom(CtxOf("tok"), nil, RoomJoinIn{Room: "hero"})
	assert.Equal(t, 422, errx.HTTPStatus(err), "a session id is required")
	_, _, err = s.joinRoom(CtxOf("tok"), nil, RoomJoinIn{Room: "hero", FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err), "an unknown session")
	_, _, err = s.joinRoom(CtxOf("tok"), nil, RoomJoinIn{Room: "#GONE", FromSessionID: "s1"})
	assert.Equal(t, 404, errx.HTTPStatus(err), "an unknown room")
}

func TestRoomMembers_View(t *testing.T) {
	f := roommocks.NewService(t)
	f.EXPECT().Members(mock.Anything, "#GONE").Return(nil, errx.NotFound("room not found"))
	f.EXPECT().Members(mock.Anything, "hero-1").Return([]roommodel.Member{
		{Session: "s1", Name: "setup work", Machine: "laptop", Why: []roommodel.Why{roommodel.WhyHeldTask, roommodel.WhyJoined}, Holds: true},
		{Session: "s2", Why: []roommodel.Why{roommodel.WhyWorkedInRepo}},
	}, nil).Once()
	s := roomsServer(t, f)

	_, out, err := s.roomMembers(CtxOf("tok"), nil, RoomMembersIn{Room: "hero-1"})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	require.Len(t, out.Members, 2)
	assert.Equal(t, RoomMemberView{SessionID: "s1", Name: "setup work", Machine: "laptop", Why: []string{"held task", "joined"}, HoldsTask: true}, out.Members[0])
	assert.Equal(t, []string{"worked in repo"}, out.Members[1].Why)

	_, _, err = s.roomMembers(CtxOf("tok"), nil, RoomMembersIn{Room: "#GONE"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomRead_OwnerLine(t *testing.T) {
	f := &RoomsSeen{Lines: []roommodel.Line{{Kind: roommodel.KindRequest, Author: "owner", Text: "do it", FromOwner: true}}}
	_, out, err := roomServer(t, f).roomRead(CtxOf("tok"), nil, RoomReadIn{Room: "HERO"})
	require.NoError(t, err)
	assert.True(t, out.Lines[0].Owner)
}
