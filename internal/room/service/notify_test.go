package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
)

// notifyEnv: session "a" holds HERO-1, "b" and "c" are open, "x" is the
// author, "e" has ended.
func notifyEnv(t *testing.T) *memberEnv {
	t.Helper()
	a, b, c, x, e := idOf("a"), idOf("b"), idOf("c"), idOf("d"), idOf("e")
	env := newMemberEnv(t, fakeSessions{
		a: open(a, "alpha"), b: open(b, ""), c: open(c, ""), x: open(x, "writer"), e: closedSession(e),
	}, "HERO", "HERO-1")
	env.act.room["HERO-1"] = []model.Hit{
		{Session: a, Why: model.WhyHeldTask, Holds: true},
		{Session: x, Why: model.WhyHeldTask, Holds: true}, // the author holds it too
		{Session: b, Why: model.WhyHeldTask},              // held it, released
	}
	return env
}

func (e *memberEnv) say(t *testing.T, name, text, kind, from string) {
	t.Helper()
	_, err := e.svc.Post(ctx1, &room.PostInput{Room: name, Text: text, Kind: kind, Author: "writer", AuthorSession: from})
	require.NoError(t, err)
}

// A mention tells exactly the named session: one short line, without the
// text of the line, naming the room and the author.
func TestNotify_Mention(t *testing.T) {
	e := notifyEnv(t)
	e.say(t, "HERO", "please look, @"+idOf("b")[:8]+" what do you think? secret-text", "", idOf("d"))
	require.Len(t, e.notes.got, 1)
	n := e.notes.got[0]
	assert.Equal(t, idOf("b"), n.session)
	assert.Equal(t, "HERO", n.room)
	assert.Contains(t, n.text, "you were mentioned in #HERO (by writer)")
	assert.Contains(t, n.text, "room_read")
	assert.NotContains(t, n.text, "secret-text", "the notification does not carry the line")
}

func TestNotify_MentionSyntax(t *testing.T) {
	cases := []struct {
		name, text string
		want       int
	}{
		{"full session id", "@" + idOf("b"), 1},
		{"8 character prefix", "hi @" + idOf("b")[:8], 1},
		{"upper case prefix", "hi @" + strings.ToUpper(idOf("b")[:8]), 1},
		{"too short", "hi @" + idOf("b")[:7], 0},
		{"glued to a word", "mail me at x@" + idOf("b")[:8], 0},
		{"unknown session", "hi @12345678", 0},
		{"plain name", "hi @alpha", 0},
		{"two mentions", "@" + idOf("b")[:8] + " and @" + idOf("c")[:8], 2},
		{"same session twice", "@" + idOf("b")[:8] + " @" + idOf("b"), 1},
		{"ended session", "@" + idOf("e")[:8], 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := notifyEnv(t)
			e.say(t, "HERO", tc.text, "", idOf("d"))
			assert.Len(t, e.notes.got, tc.want)
		})
	}
}

// A request in the room of a task goes to the sessions that hold it now,
// not to one that released it, and not to its author.
func TestNotify_RequestInHeldTaskRoom(t *testing.T) {
	e := notifyEnv(t)
	e.say(t, "HERO-1", "who takes the storage part?", "request", idOf("d"))
	require.Len(t, e.notes.got, 1)
	assert.Equal(t, idOf("a"), e.notes.got[0].session, "the holder, not the author and not the one that released")
	assert.Contains(t, e.notes.got[0].text, "a request was posted in #HERO-1")
	assert.NotContains(t, e.notes.got[0].text, "storage part")
}

// A plain say line, a request in a project room, and a request nobody
// holds the task of tell nobody.
func TestNotify_NothingToTell(t *testing.T) {
	e := notifyEnv(t)
	e.say(t, "HERO-1", "just talking", "say", idOf("d"))
	e.say(t, "HERO", "a request to the project", "request", idOf("d"))
	assert.Empty(t, e.notes.got)
}

func TestNotify_NoSelfNotification(t *testing.T) {
	e := notifyEnv(t)
	e.say(t, "HERO", "note to self @"+idOf("b")[:8], "", idOf("b"))
	assert.Empty(t, e.notes.got, "mentioning yourself tells nobody")
	e.say(t, "HERO-1", "my own request", "request", idOf("a"))
	assert.Empty(t, e.notes.to(idOf("a")), "the author holds the task and is not told about its own line")
}

// One notification per room and session in 10 minutes, whatever the reason;
// another room and the time after the window are separate.
func TestNotify_Throttle(t *testing.T) {
	e := notifyEnv(t)
	b := "@" + idOf("b")[:8]
	e.say(t, "HERO", b+" one", "", idOf("d"))
	e.say(t, "HERO", b+" two", "", idOf("d"))
	assert.Len(t, e.notes.to(idOf("b")), 1, "the second mention within 10 minutes is dropped")

	e.say(t, "HERO-1", b+" other room", "", idOf("d"))
	assert.Len(t, e.notes.to(idOf("b")), 2, "another room has its own slot")

	e.now = e.now.Add(room.NoticeWindow + time.Second)
	e.say(t, "HERO", b+" three", "", idOf("d"))
	assert.Len(t, e.notes.to(idOf("b")), 3, "after the window the room may tell again")
}

// The owner's line goes to every open member in full, as a request, with
// no throttle; it is stored as a request line from the owner.
func TestPostAsOwner_FullTextToMembers(t *testing.T) {
	e := notifyEnv(t)
	require.NoError(t, e.store.SetMembership(ctx1, "HERO-1", idOf("c"), true, e.now))
	require.NoError(t, e.store.SetMembership(ctx1, "HERO-1", idOf("e"), true, e.now)) // ended: skipped
	for i := 0; i < 3; i++ {
		l, dlv, err := e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "#hero-1", Text: "ship it today"})
		require.NoError(t, err)
		assert.Equal(t, model.Delivery{LineID: l.ID.Hex(), Members: 4, Sent: 4}, *dlv)
		assert.Equal(t, model.KindRequest, l.Kind)
		assert.True(t, l.FromOwner)
		assert.Equal(t, "owner", l.Author)
	}
	// members: a, b (released, still within the window), c (joined), x.
	for _, id := range []string{idOf("a"), idOf("b"), idOf("c"), idOf("d")} {
		got := e.notes.to(id)
		require.Len(t, got, 3, "no throttle for the owner: %s", id)
		assert.Contains(t, got[0].text, "ship it today", "the full text")
		assert.Contains(t, got[0].text, "request from the owner in #HERO-1")
		assert.Equal(t, "HERO-1", got[0].room)
	}
	assert.Empty(t, e.notes.to(idOf("e")))
	lines, err := e.svc.Read(ctx1, &room.ReadInput{Room: "HERO-1"})
	require.NoError(t, err)
	assert.Len(t, lines, 3)
}

func TestPostAsOwner_Validation(t *testing.T) {
	e := notifyEnv(t)
	_, _, err := e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "HERO", Text: "  "})
	require.Error(t, err)
	_, _, err = e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "NOPE", Text: "x"})
	require.Error(t, err)
	_, _, err = e.svc.PostAsOwner(ctx1, &room.OwnerInput{Room: "bad room!", Text: "x"})
	require.Error(t, err)
	assert.Empty(t, e.store.lines, "nothing is written on a refusal")
	assert.Empty(t, e.notes.got)
}
