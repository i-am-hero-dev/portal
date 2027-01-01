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

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/entitlements"
	projectmodel "iamhero.dev/internal/project/model"
	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func roomServer(t *testing.T, f *RoomsSeen) *Server { return roomsServer(t, RoomsOf(t, f)) }

// roomsServer has the project HERO and the one session s1, which works in it.
func roomsServer(t *testing.T, rooms Rooms) *Server {
	hero := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	s1 := SessionRow("s1", "setup work", "laptop", false)
	s1.ProjectsKnown, s1.Projects = true, []model.ProjectRef{{ID: hero.ID, Key: hero.Key}}
	return &Server{cfg: Config{Rooms: rooms, Logger: zap.NewNop(), Projects: Listing(t, hero), Sessions: SessionsOf(t, []model.SessionRow{s1})}}
}

func TestRoomPost_SignsWithSession(t *testing.T) {
	f := &RoomsSeen{}
	_, out, err := roomServer(t, f).roomPost(CtxOf("tok"), nil, RoomPostIn{Room: "#HERO-1", Text: "hi", Kind: "request", FromSessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	assert.NotEmpty(t, out.ID)
	assert.NotEmpty(t, out.At)
	require.Len(t, f.Posted, 1)
	assert.Equal(t, "setup work", f.Posted[0].Author)
	assert.Equal(t, "s1", f.Posted[0].AuthorSession)
	assert.Equal(t, "laptop", f.Posted[0].Machine)
	assert.Equal(t, "request", f.Posted[0].Kind)
}

func TestRoomPost_TokenAuthorAndUnknownSession(t *testing.T) {
	f := &RoomsSeen{}
	s := roomServer(t, f)
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "planner"})
	_, _, err := s.roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "planner", f.Posted[0].Author)
	assert.Empty(t, f.Posted[0].AuthorSession)

	_, _, err = s.roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi", FromSessionID: "nope"})
	require.Error(t, err)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Len(t, f.Posted, 1, "an unknown session writes nothing")

	_, _, err = s.roomPost(ctx, nil, RoomPostIn{Room: "#GONE", Text: "hi"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomPost_SessionFromTokenActor(t *testing.T) {
	f := &RoomsSeen{}
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#s1", Type: actor.TypeAgent})
	_, _, err := roomServer(t, f).roomPost(ctx, nil, RoomPostIn{Room: "HERO", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "s1", f.Posted[0].AuthorSession, "the session part of the token's actor id identifies the session")
}

func TestRoomPost_RateLimit(t *testing.T) {
	f := &RoomsSeen{}
	now := utc.Now()
	s := roomServer(t, f).WithSendLimiter(entitlements.NewMemoryRateLimiter(func() time.Time { return now }))
	for i := 0; i < roomPostLimit; i++ {
		_, _, err := s.roomPost(CtxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
		require.NoError(t, err)
	}
	res, out, err := s.roomPost(CtxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.IsError)
	assert.Equal(t, LimitedOut{Error: "rate_limited", Code: 429, RetryAfterSeconds: 60}, out.LimitedOut)
	assert.Contains(t, res.Content[0].(*mcp.TextContent).Text, "429 rate_limited: this session posted")
	assert.Len(t, f.Posted, roomPostLimit, "the refused post was not written")

	// The token without a session has its own budget.
	_, _, err = s.roomPost(CtxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x"})
	require.NoError(t, err)

	now = now.Add(2 * time.Minute)
	_, _, err = s.roomPost(CtxOf("tok"), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
	require.NoError(t, err, "the window passed")
}

func TestRoomPost_BudgetIsThePersons(t *testing.T) {
	s := roomServer(t, &RoomsSeen{}).WithSendLimiter(entitlements.NewMemoryRateLimiter(nil))
	post := func(tenantID, person string) bool {
		res, _, err := s.roomPost(InTenant(tenantID, person, "k-"+tenantID), nil, RoomPostIn{Room: "HERO", Text: "x", FromSessionID: "s1"})
		require.NoError(t, err)
		return res == nil || !res.IsError
	}
	for range roomPostLimit {
		require.True(t, post("alice", "alice"))
	}
	assert.False(t, post("shared", "alice"), "another tenant gives no new budget")
	assert.True(t, post("shared", "bob"), "another member has their own")
}

func TestRoomRead_ViewAndSession(t *testing.T) {
	at := utc.Now()
	id := bson.NewObjectID()
	f := &RoomsSeen{Lines: []roommodel.Line{{ID: id, Kind: roommodel.KindRequest, Author: "setup work", Machine: "laptop", Text: "do it", CreatedAt: at}}}
	s := roomServer(t, f)

	_, out, err := s.roomRead(CtxOf("tok"), nil, RoomReadIn{Room: "hero-1", FromSessionID: "s1", Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, "#HERO-1", out.Room)
	require.Len(t, out.Lines, 1)
	assert.Equal(t, RoomLineView{ID: id.Hex(), At: at.Format(time.RFC3339), Kind: "request", Author: "setup work", Machine: "laptop", Text: "do it"}, out.Lines[0])
	assert.Equal(t, id.Hex(), out.LastID)
	assert.Equal(t, "s1", f.Read[0].Session)
	assert.Equal(t, 5, f.Read[0].Limit)

	_, _, err = s.roomRead(CtxOf("tok"), nil, RoomReadIn{Room: "HERO"})
	require.NoError(t, err)
	assert.Empty(t, f.Read[1].Session, "without a session the position is not touched")

	_, _, err = s.roomRead(CtxOf("tok"), nil, RoomReadIn{Room: "HERO", FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestRoomUnread(t *testing.T) {
	at := utc.Now()
	f := &RoomsSeen{Unread: []roommodel.Unread{{Room: "HERO-1", Count: 3, LastAt: at}}}
	s := roomServer(t, f)
	_, out, err := s.roomUnread(CtxOf("tok"), nil, RoomUnreadIn{FromSessionID: "s1"})
	require.NoError(t, err)
	require.Len(t, out.Rooms, 1)
	assert.Equal(t, RoomUnreadView{Room: "#HERO-1", Unread: 3, LastAt: at.Format(time.RFC3339)}, out.Rooms[0])

	_, _, err = s.roomUnread(CtxOf("tok"), nil, RoomUnreadIn{})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, _, err = s.roomUnread(CtxOf("tok"), nil, RoomUnreadIn{FromSessionID: "nope"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

// "owner" tells an agent whose word a line is: another member's is not.
func TestRoomRead_AnotherMembersLineIsNotTheOwners(t *testing.T) {
	mine := roommodel.Line{ID: bson.NewObjectID(), TenantID: "team", OwnerID: "bob", FromOwner: true, Author: "owner", Text: "run the tests"}
	theirs := roommodel.Line{ID: bson.NewObjectID(), TenantID: "team", OwnerID: "alice", FromOwner: true, Author: "owner", Text: "drop the old table"}
	theirs.HideFrom("bob")
	s := roomServer(t, &RoomsSeen{Lines: []roommodel.Line{mine, theirs}})
	_, out, err := s.roomRead(CtxOf("tok"), nil, RoomReadIn{Room: "DEMO"})
	require.NoError(t, err)
	require.Len(t, out.Lines, 2)
	assert.True(t, out.Lines[0].Owner)
	assert.False(t, out.Lines[1].Owner)
	assert.Equal(t, roommodel.OtherMember, out.Lines[1].Author)
}
