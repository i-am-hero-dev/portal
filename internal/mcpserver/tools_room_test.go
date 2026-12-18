package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/room"
	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// fakeRooms records what reached the room service.
type fakeRooms struct {
	room.Service
	posted []room.PostInput
	read   []room.ReadInput
	lines  []roommodel.Line
	unread []roommodel.Unread
}

func (f *fakeRooms) Post(_ context.Context, in *room.PostInput) (*roommodel.Line, error) {
	if in.Room == "#GONE" {
		return nil, errx.NotFound("room not found: #GONE")
	}
	f.posted = append(f.posted, *in)
	return &roommodel.Line{ID: bson.NewObjectID(), Room: "HERO-1", CreatedAt: utc.Now()}, nil
}

func (f *fakeRooms) Read(_ context.Context, in *room.ReadInput) ([]roommodel.Line, error) {
	f.read = append(f.read, *in)
	return f.lines, nil
}

func (f *fakeRooms) Unread(context.Context, string) ([]roommodel.Unread, error) { return f.unread, nil }

// getSessions answers GetSession for the known sessions only.
type getSessions struct {
	agentevent.SessionList
	rows map[string]model.SessionRow
}

func (g getSessions) GetSession(_ context.Context, id string) (*model.SessionRow, error) {
	r, ok := g.rows[id]
	if !ok {
		return nil, agentevent.ErrSessionNotFound
	}
	return &r, nil
}

func roomServer(f *fakeRooms) *Server {
	return &Server{cfg: Config{Rooms: f, Logger: zap.NewNop(), Sessions: getSessions{rows: map[string]model.SessionRow{
		"s1": row("s1", "setup work", "laptop", false),
	}}}}
}

func TestRoomPost_SignsWithSession(t *testing.T) {
	f := &fakeRooms{}
	_, out, err := roomServer(f).roomPost(ctxOf("tok"), nil, RoomPostIn{Room: "#HERO-1", Text: "hi", Kind: "request", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	assert.NotEmpty(t, out.ID)
	assert.NotEmpty(t, out.At)
	require.Len(t, f.posted, 1)
	assert.Equal(t, "setup work", f.posted[0].Author)
	assert.Equal(t, "s1", f.posted[0].AuthorSession)
	assert.Equal(t, "laptop", f.posted[0].Machine)
	assert.Equal(t, "request", f.posted[0].Kind)
}

func TestRoomPost_TokenAuthorAndUnknownSession(t *testing.T) {
	f := &fakeRooms{}
	s := roomServer(f)
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "planner"})
	_, _, err := s.roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "planner", f.posted[0].Author)
	assert.Empty(t, f.posted[0].AuthorSession)

	_, _, err = s.roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi", FromSessionID: "nope"})
	require.Error(t, err)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Len(t, f.posted, 1, "an unknown session writes nothing")

	_, _, err = s.roomPost(ctx, nil, RoomPostIn{Room: "#GONE", Text: "hi"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomPost_SessionFromTokenActor(t *testing.T) {
	f := &fakeRooms{}
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#s1", Type: actor.TypeAgent})
	_, _, err := roomServer(f).roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "s1", f.posted[0].AuthorSession, "the session part of the token's actor id identifies the session")
}

func TestRoomPost_RateLimit(t *testing.T) {
	f := &fakeRooms{}
	now := utc.Now()
	s := roomServer(f).WithSendLimiter(entitlements.NewMemoryRateLimiter(func() time.Time { return now }))
	for i := 0; i < roomPostLimit; i++ {
		_, _, err := s.roomPost(ctxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
		require.NoError(t, err)
	}
	res, out, err := s.roomPost(ctxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.IsError)
	assert.Equal(t, LimitedOut{Error: "rate_limited", Code: 429, RetryAfterSeconds: 60}, out.LimitedOut)
	assert.Contains(t, res.Content[0].(*mcp.TextContent).Text, "429 rate_limited: this session posted")
	assert.Len(t, f.posted, roomPostLimit, "the refused post was not written")

	// The token without a session has its own budget.
	_, _, err = s.roomPost(ctxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x"})
	require.NoError(t, err)

	now = now.Add(2 * time.Minute)
	_, _, err = s.roomPost(ctxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
	require.NoError(t, err, "the window passed")
}

func TestRoomRead_ViewAndSession(t *testing.T) {
	at := utc.Now()
	id := bson.NewObjectID()
	f := &fakeRooms{lines: []roommodel.Line{{ID: id, Kind: roommodel.KindRequest, Author: "setup work", Machine: "laptop", Text: "do it", CreatedAt: at}}}
	s := roomServer(f)

	_, out, err := s.roomRead(ctxOf("tok"), nil, RoomReadIn{Room: "hero-1", FromSessionID: "s1", Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	require.Len(t, out.Lines, 1)
	assert.Equal(t, RoomLineView{ID: id.Hex(), At: at.Format(time.RFC3339), Kind: "request", Author: "setup work", Machine: "laptop", Text: "do it"}, out.Lines[0])
	assert.Equal(t, id.Hex(), out.LastID)
	assert.Equal(t, "s1", f.read[0].Session)
	assert.Equal(t, 5, f.read[0].Limit)

	_, _, err = s.roomRead(ctxOf("tok"), nil, RoomReadIn{Room: "HERO"})
	require.NoError(t, err)
	assert.Empty(t, f.read[1].Session, "without a session the position is not touched")

	_, _, err = s.roomRead(ctxOf("tok"), nil, RoomReadIn{Room: "HERO", FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomUnread(t *testing.T) {
	at := utc.Now()
	f := &fakeRooms{unread: []roommodel.Unread{{Room: "HERO-1", Count: 3, LastAt: at}}}
	s := roomServer(f)
	_, out, err := s.roomUnread(ctxOf("tok"), nil, RoomUnreadIn{FromSessionID: "s1"})
	require.NoError(t, err)
	require.Len(t, out.Rooms, 1)
	assert.Equal(t, RoomUnreadView{Room: "#HERO-1", Unread: 3, LastAt: at.Format(time.RFC3339)}, out.Rooms[0])

	_, _, err = s.roomUnread(ctxOf("tok"), nil, RoomUnreadIn{})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, _, err = s.roomUnread(ctxOf("tok"), nil, RoomUnreadIn{FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}
