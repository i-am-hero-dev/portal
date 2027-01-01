package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room"
	roommocks "iamhero.dev/internal/room/mocks"
	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// RoomsSeen is what reached the room service, and what it answers a read with.
type RoomsSeen struct {
	Posted []room.PostInput
	Read   []room.ReadInput
	Lines  []roommodel.Line
	Unread []roommodel.Unread
}

// RoomsOf is a room service that has no room #GONE.
func RoomsOf(t testing.TB, f *RoomsSeen) *roommocks.Service {
	m := roommocks.NewService(t)
	gone := mock.MatchedBy(func(in *room.PostInput) bool { return in.Room == "#GONE" })
	m.EXPECT().Post(mock.Anything, gone).Return(nil, errx.NotFound("room not found: #GONE")).Maybe()
	m.EXPECT().Post(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *room.PostInput) (*roommodel.Line, error) {
		f.Posted = append(f.Posted, *in)
		return &roommodel.Line{ID: bson.NewObjectID(), Room: "HERO-1", CreatedAt: utc.Now()}, nil
	}).Maybe()
	m.EXPECT().Read(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *room.ReadInput) ([]roommodel.Line, error) {
		f.Read = append(f.Read, *in)
		return f.Lines, nil
	}).Maybe()
	m.EXPECT().Unread(mock.Anything, mock.Anything).Return(f.Unread, nil).Maybe()
	return m
}
