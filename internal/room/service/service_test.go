package service

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// memStore keeps lines and cursors in memory; ordering follows insertion.
type memStore struct {
	lines   []model.Line
	cursors map[string]model.Cursor // session|room
	members map[memberKey]model.Membership
	notices map[memberKey]time.Time
}

func newMemStore() *memStore { return &memStore{cursors: map[string]model.Cursor{}} }

func (m *memStore) Insert(_ context.Context, l *model.Line) error {
	m.lines = append(m.lines, *l)
	return nil
}

func (m *memStore) inRoom(name string) []model.Line {
	var out []model.Line
	for i := range m.lines {
		if m.lines[i].Room == name {
			out = append(out, m.lines[i])
		}
	}
	return out
}

func (m *memStore) Find(_ context.Context, name string, id bson.ObjectID) (*model.Line, error) {
	all := m.inRoom(name)
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, errx.NotFound("room line not found")
}

func (m *memStore) Newest(_ context.Context, name string, limit int) ([]model.Line, error) {
	all := m.inRoom(name)
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, nil
}

func (m *memStore) After(_ context.Context, name string, after *model.Line, limit int) ([]model.Line, error) {
	var out []model.Line
	all := m.inRoom(name)
	for i := range all {
		if all[i].ID.Hex() > after.ID.Hex() && len(out) < limit {
			out = append(out, all[i])
		}
	}
	return out, nil
}

func (m *memStore) Cursor(_ context.Context, session, name string) (*model.Cursor, error) {
	c, ok := m.cursors[session+"|"+name]
	if !ok {
		return nil, errx.NotFound("no read position")
	}
	return &c, nil
}

func (m *memStore) SetCursor(_ context.Context, session, name string, line *model.Line, at time.Time) error {
	m.cursors[session+"|"+name] = model.Cursor{Session: session, Room: name, LineID: line.ID, LineAt: line.CreatedAt, UpdatedAt: at}
	return nil
}

func (m *memStore) Cursors(_ context.Context, session string) ([]model.Cursor, error) {
	var out []model.Cursor
	for _, c := range m.cursors {
		if c.Session == session {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memStore) PostedRooms(_ context.Context, session string) ([]string, error) {
	seen := map[string]bool{}
	for i := range m.lines {
		seen[m.lines[i].Room] = seen[m.lines[i].Room] || m.lines[i].AuthorSession == session
	}
	var out []string
	for r, ok := range seen {
		if ok {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (m *memStore) CountUnread(_ context.Context, name, session string, cur *model.Cursor) (int64, time.Time, error) {
	var n int64
	var last time.Time
	all := m.inRoom(name)
	for i := range all {
		last = all[i].CreatedAt
		if all[i].AuthorSession != session && (cur == nil || all[i].ID.Hex() > cur.LineID.Hex()) {
			n++
		}
	}
	return n, last, nil
}

// visible lists the room names that exist for the test caller.
type visible map[string]bool

func (v visible) Resolve(_ context.Context, ref model.Ref) error {
	if !v[ref.Name] {
		return errx.NotFound("room not found: #" + ref.Name)
	}
	return nil
}

func newSvc(t *testing.T, store *memStore, rooms ...string) *Service {
	t.Helper()
	v := visible{}
	for _, r := range rooms {
		v[r] = true
	}
	svc, err := New(Config{Storage: store, Resolver: v})
	require.NoError(t, err)
	return svc
}

var ctx1 = tenant.Set(context.Background(), "t1")

func post(t *testing.T, svc *Service, name, text, session string) *model.Line {
	t.Helper()
	l, err := svc.Post(ctx1, &room.PostInput{Room: name, Text: text, Author: "a", AuthorSession: session})
	require.NoError(t, err)
	return l
}

func TestService_Post_NormalizesAndStores(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO-478")
	l, err := svc.Post(ctx1, &room.PostInput{Room: "#hero-478", Text: "  hi  ", Author: "a", Machine: "m1"})
	require.NoError(t, err)
	assert.Equal(t, "HERO-478", l.Room)
	assert.Equal(t, "HERO", l.ProjectKey)
	assert.Equal(t, model.KindSay, l.Kind)
	assert.Equal(t, "hi", l.Text)
	assert.Equal(t, "t1", l.TenantID)
	assert.WithinDuration(t, utc.Now(), l.CreatedAt, time.Minute)
	assert.Len(t, store.lines, 1)
}

func TestService_Post_Validation(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO")
	cases := map[string]room.PostInput{
		"bad room":       {Room: "HERO; drop", Text: "x", Author: "a"},
		"empty room":     {Room: "", Text: "x", Author: "a"},
		"empty text":     {Room: "HERO", Text: "   ", Author: "a"},
		"long text":      {Room: "HERO", Text: strings.Repeat("я", 2001), Author: "a"},
		"system kind":    {Room: "HERO", Text: "x", Kind: "system", Author: "a"},
		"unknown kind":   {Room: "HERO", Text: "x", Kind: "shout", Author: "a"},
		"missing author": {Room: "HERO", Text: "x"},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Post(ctx1, &in)
			require.Error(t, err)
			assert.Equal(t, 422, errx.HTTPStatus(err))
		})
	}
	assert.Empty(t, store.lines, "nothing is written on a refusal")
	_, err := svc.Post(ctx1, &room.PostInput{Room: "HERO", Text: strings.Repeat("я", 2000), Kind: "request", Author: strings.Repeat("я", 200)})
	require.NoError(t, err, "2000 letters, kind request and a name of 200 letters are fine")
}

func TestService_Post_UnknownRoomWritesNothing(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO")
	_, err := svc.Post(ctx1, &room.PostInput{Room: "#NOPE-1", Text: "x", Author: "a"})
	require.Error(t, err)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Empty(t, store.lines)
}

func TestService_Read_Modes(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO")
	ids := make([]string, 0, 4)
	for _, txt := range []string{"1", "2", "3", "4"} {
		ids = append(ids, post(t, svc, "HERO", txt, "").ID.Hex())
	}
	got, err := svc.Read(ctx1, &room.ReadInput{Room: "hero", Limit: 2})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "3", got[0].Text, "newest lines, oldest first")

	got, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Since: ids[1]})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "3", got[0].Text)

	_, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Since: "zzz"})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Since: bson.NewObjectID().Hex()})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Limit: -1})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, err = svc.Read(ctx1, &room.ReadInput{Room: "OTHER"})
	assert.Equal(t, 404, errx.HTTPStatus(err))
}

func TestService_Read_RemembersSessionPosition(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO")
	post(t, svc, "HERO", "a", "")
	post(t, svc, "HERO", "b", "")

	got, err := svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1"})
	require.NoError(t, err)
	assert.Len(t, got, 2, "the first read gives the newest lines")

	got, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1"})
	require.NoError(t, err)
	assert.Empty(t, got, "nothing new")

	post(t, svc, "HERO", "c", "")
	got, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "c", got[0].Text)

	// Another session has its own position; an explicit since moves nothing.
	got, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s2"})
	require.NoError(t, err)
	assert.Len(t, got, 3)
	post(t, svc, "HERO", "d", "")
	_, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1", Since: got[2].ID.Hex()})
	require.NoError(t, err)
	got, err = svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1"})
	require.NoError(t, err)
	require.Len(t, got, 1, "the explicit since did not move the position")
}

func TestService_Unread(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store, "HERO", "HERO-1", "HERO-2")
	post(t, svc, "HERO", "old", "other")
	post(t, svc, "HERO-1", "mine", "s1") // s1 has spoken here
	post(t, svc, "HERO-1", "reply", "other")
	post(t, svc, "HERO-2", "elsewhere", "other") // s1 never touched it

	_, err := svc.Read(ctx1, &room.ReadInput{Room: "HERO", Session: "s1"}) // s1 has read HERO
	require.NoError(t, err)
	post(t, svc, "HERO", "new", "other")

	got, err := svc.Unread(ctx1, "s1")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "HERO", got[0].Room)
	assert.EqualValues(t, 1, got[0].Count)
	assert.Equal(t, "HERO-1", got[1].Room)
	assert.EqualValues(t, 1, got[1].Count, "the session's own line does not count")

	// A room that is no longer visible is left out.
	svc2 := newSvc(t, store, "HERO")
	got, err = svc2.Unread(ctx1, "s1")
	require.NoError(t, err)
	require.Len(t, got, 1)
}
