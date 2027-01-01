package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

type memSeen map[string]time.Time

func (m memSeen) SeenAt(_ context.Context, id bson.ObjectID, tab string) (time.Time, error) {
	return m[id.Hex()+tab], nil
}

func (m memSeen) MarkSeen(_ context.Context, id bson.ObjectID, tab string, at time.Time) error {
	m[id.Hex()+tab] = at
	return nil
}

type listComments []*model.Comment

// CountNotByUserSince counts like the database does: not the owner's, not
// the old ones without an author type, only after since.
func (l listComments) CountNotByUserSince(_ context.Context, _ string, since time.Time) (int, error) {
	n := 0
	for _, c := range l {
		if c.AuthorType != "" && c.AuthorType != "user" && c.CreatedAt.After(since) {
			n++
		}
	}
	return n, nil
}

// roomLines answers NewLines from fixed times of agent lines.
type roomLines struct {
	at   []time.Time
	room string
}

func (r *roomLines) NewLines(_ context.Context, name string, since time.Time) (int, error) {
	r.room = name
	n := 0
	for _, a := range r.at {
		if a.After(since) {
			n++
		}
	}
	return n, nil
}

// Two agent comments and one of the owner after the last look: badge 2.
// Comments before it and old comments without an author type do not count.
func TestTabBadges_CommentsSinceLastSeen(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	id := bson.NewObjectID()
	seen := memSeen{id.Hex() + TabComments: t0}
	comments := listComments{
		{AuthorType: "agent", CreatedAt: t0.Add(-time.Minute)}, // before the look
		{AuthorType: "agent", CreatedAt: t0.Add(time.Minute)},
		{AuthorType: "agent", CreatedAt: t0.Add(2 * time.Minute)},
		{AuthorType: "user", CreatedAt: t0.Add(3 * time.Minute)}, // the owner's own
		{AuthorType: "", CreatedAt: t0.Add(4 * time.Minute)},     // old user comment
	}
	rooms := &roomLines{at: []time.Time{t0.Add(time.Minute)}}
	b, err := NewTabBadges(seen, comments, rooms)
	require.NoError(t, err)
	b.SetClock(func() time.Time { return t0.Add(time.Hour) })

	got, err := b.Badges(context.Background(), id.Hex(), "HERO-7", "history", true)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{TabComments: 2, TabRoom: 1}, got, "the room was never opened: every agent line is new")
	assert.Equal(t, "HERO-7", rooms.room)
}

// The open tab is marked seen and gets no badge; opening it again later
// clears what it counted.
func TestTabBadges_OpenTabIsSeen(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	id := bson.NewObjectID()
	seen := memSeen{}
	rooms := &roomLines{at: []time.Time{t0.Add(time.Minute)}}
	b, err := NewTabBadges(seen, listComments{{AuthorType: "agent", CreatedAt: t0}}, rooms)
	require.NoError(t, err)
	now := t0.Add(2 * time.Minute)
	b.SetClock(func() time.Time { return now })

	got, err := b.Badges(context.Background(), id.Hex(), "HERO-7", TabRoom, true)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{TabComments: 1}, got, "no badge on the open room tab")
	assert.Equal(t, now, seen[id.Hex()+TabRoom])

	got, err = b.Badges(context.Background(), id.Hex(), "HERO-7", TabComments, true)
	require.NoError(t, err)
	assert.Empty(t, got, "the room was seen after its line; comments are open")
}

// Without a room counter only comments are counted; a bad id is refused.
func TestTabBadges_NoRoomsAndBadID(t *testing.T) {
	b, err := NewTabBadges(memSeen{}, listComments{}, nil)
	require.NoError(t, err)
	got, err := b.Badges(context.Background(), bson.NewObjectID().Hex(), "HERO-7", TabComments, true)
	require.NoError(t, err)
	assert.Empty(t, got)
	_, err = b.Badges(context.Background(), "nope", "HERO-7", TabComments, true)
	require.Error(t, err)
	_, err = NewTabBadges(nil, listComments{}, nil)
	require.Error(t, err)
}

// mark=false (the room tab before its log is on screen) counts but marks
// nothing, so a log that then fails to load keeps the unread lines.
func TestTabBadges_NoMarkKeepsUnread(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	id := bson.NewObjectID()
	seen := memSeen{}
	rooms := &roomLines{at: []time.Time{t0.Add(time.Minute)}}
	b, err := NewTabBadges(seen, listComments{}, rooms)
	require.NoError(t, err)
	b.SetClock(func() time.Time { return t0.Add(2 * time.Minute) })

	_, err = b.Badges(context.Background(), id.Hex(), "HERO-7", TabRoom, false)
	require.NoError(t, err)
	assert.Empty(t, seen, "nothing marked")
	got, err := b.Badges(context.Background(), id.Hex(), "HERO-7", TabComments, true)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{TabRoom: 1}, got, "the room line is still unread")
}
