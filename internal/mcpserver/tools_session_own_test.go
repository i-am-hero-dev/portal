package mcpserver_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/errx"
)

func askAs(s *mcpserver.Server, caller, session string) error {
	_, _, err := mcpserver.AskOwner(s, mcpserver.CtxOf(caller), nil, mcpserver.AskOwnerIn{
		TaskKey: "DEMO-1", SessionID: session,
		Questions: []mcpserver.QuestionIn{{Text: "A or B?", Why: "w", Recommended: "A", Tried: "docs", OwnerHands: "their word", Kind: "access"}},
	})
	return err
}

func TestAskOwner_TheAnswerGoesToTheAskerOrTheTasksProject(t *testing.T) {
	o := ownRig(t)
	s := o.s
	require.NoError(t, askAs(s, "tok#7-100-5", "bbbbbbbb-film"), "its own session, on a task of another project")
	require.NoError(t, askAs(s, "tok", "aaaaaaaa-demo"), "a session of the task's project")
	require.NoError(t, askAs(s, "tok", ""), "no session: the answer stays on the task")
	require.NoError(t, askAs(s, "tok", "not-reported"), "no hook has reported it: nothing can reach it")
	require.Len(t, o.asked, 4)

	err := askAs(s, "tok#7-100-5", "cccccccc-other")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "is not your session, and it works in FILM, not in DEMO")
	require.ErrorContains(t, askAs(s, "new#7-100-5", "bbbbbbbb-film"), "cannot be recognised as yours", "the same process name with another token")
	err = askAs(s, "tok", "bbbbbbbb-film")
	require.ErrorContains(t, err, "cannot be recognised as yours")
	require.ErrorContains(t, err, "leave session_id out")
	err = askAs(s, "tok#7-100-5", "dddddddd-none")
	require.ErrorContains(t, err, "works in no project")
	assert.Len(t, o.asked, 4, "a refused question is not stored")

	_, _, err = mcpserver.AskOwner(s, mcpserver.CtxOf("tok"), nil, mcpserver.AskOwnerIn{TaskKey: "DEMO-1", SessionID: "bbbbbbbb-film", Questions: []mcpserver.QuestionIn{{Text: "A or B?", Answer: "B"}}})
	require.NoError(t, err, "a recorded decision is answered to nobody")

	o.rows[3].ProjectsKnown = false
	require.ErrorIs(t, askAs(s, "tok", "cccccccc-other"), mcpserver.ErrProjectsUnread)
	o.cfg.Sessions = mcpserver.UnreadableSessions(t, errors.New("db down"))
	s = mcpserver.Bare(&o.cfg)
	require.ErrorContains(t, askAs(s, "tok#7-100-5", "bbbbbbbb-film"), "db down")
}

func TestAskOwner_TheHolderOfTheTaskMayAsk(t *testing.T) {
	o := ownRig(t)
	s := o.s
	rows := o.rows
	rows[3].TaskID = &o.task.ID
	require.NoError(t, askAs(s, "tok", "cccccccc-other"))
}

func TestJoinRoom_OwnSessionOrTheRoomsProject(t *testing.T) {
	o := ownRig(t)
	s := o.s
	join := func(caller, room, session string) error {
		_, _, err := mcpserver.JoinRoom(s, mcpserver.CtxOf(caller), nil, mcpserver.RoomJoinIn{Room: room, FromSessionID: session})
		return err
	}
	require.NoError(t, join("tok#7-100-5", "#DEMO", "bbbbbbbb-film"), "its own session may join any room it sees")
	require.NoError(t, join("tok", "#demo-1", "aaaaaaaa-demo"), "a session of the project")
	require.Len(t, o.joined, 2)

	err := join("tok#7-100-5", "#DEMO", "cccccccc-other")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "is not your session, and it works in FILM, not in DEMO. It did not join.")
	assert.Equal(t, 404, errx.HTTPStatus(join("tok", "#NOPE", "cccccccc-other")), "no such room")
	assert.Equal(t, 422, errx.HTTPStatus(join("tok", "#not a room", "cccccccc-other")))
	o.rows[3].ProjectsKnown = false
	require.ErrorIs(t, join("tok", "#DEMO", "cccccccc-other"), mcpserver.ErrProjectsUnread)
	assert.Len(t, o.joined, 2)
}

func TestRoomPost_NotSignedWithAnotherSession(t *testing.T) {
	o := ownRig(t)
	s := o.s
	say := func(caller, session, text string) error {
		_, _, err := mcpserver.RoomPost(s, mcpserver.CtxOf(caller), nil, mcpserver.RoomPostIn{Room: "#DEMO", Text: text, FromSessionID: session})
		return err
	}
	require.NoError(t, say("tok#7-100-5", "", "I am @bbbbbbbb"), "its own session, though the line is not signed")
	require.NoError(t, say("tok#7-100-5", "aaaaaaaa-demo", "hi"), "a session of the project")
	require.NoError(t, say("tok", "bbbbbbbb-film", "hi"), "a client that does not name its session is believed")
	require.NoError(t, say("new#7-100-5", "bbbbbbbb-film", "hi"), "its own session after a new login: iamhero cannot tell")
	require.Len(t, o.room.Posted, 4)
	require.ErrorContains(t, say("new#8-100-5", "bbbbbbbb-film", "hi"), "is not your session", "another machine")
	require.ErrorContains(t, say("tok#7-100-5", "cccccccc-other", "hi"), "is not your session, and it works in FILM, not in DEMO. The line was not written.")
	assert.Equal(t, 404, errx.HTTPStatus(func() error {
		_, _, err := mcpserver.RoomPost(s, mcpserver.CtxOf("tok#7-100-5"), nil, mcpserver.RoomPostIn{Room: "#NOPE", Text: "hi", FromSessionID: "cccccccc-other"})
		return err
	}()))
	assert.Len(t, o.room.Posted, 4)
}

func TestRoomPost_MentionsOnlySessionsOfTheRoom(t *testing.T) {
	o := ownRig(t)
	s := o.s
	say := func(text string) error {
		_, _, err := mcpserver.RoomPost(s, mcpserver.CtxOf("tok#7-100-5"), nil, mcpserver.RoomPostIn{Room: "#DEMO-1", Text: text, FromSessionID: "bbbbbbbb-film"})
		return err
	}
	require.NoError(t, say("@aaaaaaaa look"), "a session of the project")
	require.NoError(t, say("I am @bbbbbbbb"), "itself: nobody is told")
	require.NoError(t, say("@eeeeeeee who?"), "names no session")
	require.Len(t, o.room.Posted, 3)

	err := say("@aaaaaaaa and @cccccccc look")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "session cccccccc-other works in FILM, not in DEMO, and takes no part in #DEMO-1. The line was not written.")
	assert.Len(t, o.room.Posted, 3)

	o.listening = "DEMO-1|cccccccc-other"
	require.NoError(t, say("@cccccccc thanks"), "it joined or spoke here")

	rows := o.rows
	rows[5].ProjectsKnown = false
	require.ErrorIs(t, say("@dddddddd look"), mcpserver.ErrProjectsUnread)
	rows[5].Closed = true
	require.NoError(t, say("@dddddddd look"), "an ended session is told nothing")
	rows[5].Closed, rows[5].TaskKey = false, "DEMO-7"
	require.NoError(t, say("@dddddddd look"), "it holds a task of the project")
}
