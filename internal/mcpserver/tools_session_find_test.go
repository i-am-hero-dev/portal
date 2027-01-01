package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// findServer is a server over these rows, older ones only read by id, and what it sent.
func findServer(t *testing.T, f *sentBox, rows []model.SessionRow, older ...model.SessionRow) *mcpserver.Server {
	return mcpserver.Bare(&mcpserver.Config{
		Projects: mcpserver.Listing(t), SessionMessages: messengerOf(t, f), Sessions: mcpserver.SessionsOf(t, rows, older...), Logger: zap.NewNop(),
	})
}

// openRows are three open sessions on two machines and one that ended.
func openRows() []model.SessionRow {
	return []model.SessionRow{
		mcpserver.SessionRow("s-pr", "PR #185 in backend", "work-laptop", false),
		mcpserver.SessionRow("s-setup", "iamhero setup", "work-laptop", false),
		mcpserver.SessionRow("s-old", "nc-d2", "work-laptop", true),
		mcpserver.SessionRow("s-mac", "iamhero setup", "desk-mac", false),
	}
}

func TestListSessions_FilterByMachineAndQueryHidesEnded(t *testing.T) {
	s := findServer(t, &sentBox{}, openRows())
	_, out, err := mcpserver.ListSessions(s, context.Background(), nil, mcpserver.ListSessionsIn{SessionFilter: mcpserver.SessionFilter{Machine: "LAPTOP", Query: "pr #185"}})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 1)
	assert.Equal(t, "s-pr", out.Sessions[0].SessionID)

	_, out, err = mcpserver.ListSessions(s, context.Background(), nil, mcpserver.ListSessionsIn{SessionFilter: mcpserver.SessionFilter{Machine: "laptop"}})
	require.NoError(t, err)
	assert.Len(t, out.Sessions, 2, "the ended nc-d2 is left out")

	_, out, err = mcpserver.ListSessions(s, context.Background(), nil, mcpserver.ListSessionsIn{SessionFilter: mcpserver.SessionFilter{Query: "nc-d2"}, IncludeEnded: true})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 1)
	assert.True(t, out.Sessions[0].Ended)
	assert.NotEmpty(t, out.Sessions[0].EndedAt)
}

func TestSendSessionMessage_ToFilter(t *testing.T) {
	m := &sentBox{}
	s := findServer(t, m, openRows())
	_, out, err := mcpserver.SendSessionMessage(s, context.Background(), nil, mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Machine: "laptop", Query: "setup"}, Text: "update"})
	require.NoError(t, err)
	assert.Equal(t, []string{"s-setup"}, m.to)
	assert.Equal(t, "s-setup", out.SessionID)
}

func TestSendSessionMessage_AmbiguousOrNoMatchSendsNothing(t *testing.T) {
	m := &sentBox{}
	s := findServer(t, m, openRows())
	_, _, err := mcpserver.SendSessionMessage(s, context.Background(), nil, mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Query: "setup"}, Text: "x"})
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "s-setup")
	assert.Contains(t, err.Error(), "s-mac")

	_, _, err = mcpserver.SendSessionMessage(s, context.Background(), nil, mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Query: "nc-d2"}, Text: "x"})
	require.Error(t, err, "an ended session is not a target")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Empty(t, m.to)
}

func TestGetSessionMessage_StateAndAnswers(t *testing.T) {
	now := utc.Now()
	seen := now.Add(-time.Minute)
	sent := &agentmsg.Message{ID: bson.NewObjectID(), SessionID: "s-setup", CreatedAt: now.Add(-2 * time.Minute), DeliveredAt: &seen, DeliveredVia: "runner", SeenAt: &seen}
	ans := agentmsg.Message{ID: bson.NewObjectID(), SessionID: "s-setup", Kind: agentmsg.KindReply, CreatedAt: now, Text: "done"}
	s := findServer(t, &sentBox{status: sent, answers: []agentmsg.Message{ans}}, openRows())

	_, out, err := mcpserver.GetSessionMessage(s, context.Background(), nil, mcpserver.GetSessionMessageIn{MessageID: sent.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, "seen", out.State)
	assert.Equal(t, "runner", out.Via)
	require.Len(t, out.Answers, 1)
	assert.Equal(t, "done", out.Answers[0].Text)
	assert.Equal(t, "s-setup", out.Answers[0].FromSession)
}

// A message to an ended session is refused before anything is queued, and
// the error names the open sessions with the same folder on that machine;
// a live target is sent to as before.
func TestSendSessionMessage_EndedSessionIsRefused(t *testing.T) {
	m := &sentBox{}
	s := findServer(t, m, openRows())
	_, _, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: "s-old", Text: "review please"})
	require.Error(t, err)
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Empty(t, m.to, "nothing queued for an ended session")
	assert.Contains(t, err.Error(), "session s-old ended at ")
	assert.Contains(t, err.Error(), "it was not sent")
	assert.Contains(t, err.Error(), "s-pr")
	assert.Contains(t, err.Error(), "s-setup")
	assert.NotContains(t, err.Error(), "s-mac", "not a session on another machine")

	_, out, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: "s-pr", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "queued", out.Status)
	assert.Equal(t, []string{"s-pr"}, m.to)
}

// An empty folder or name matches nothing: an ended session without a name
// and folder gets no alternatives, even though other sessions on the
// machine have no name or folder either.
func TestSendSessionMessage_EndedSessionEmptyFieldsMatchNothing(t *testing.T) {
	bare := func(id string, closed bool) model.SessionRow {
		r := mcpserver.SessionRow(id, "", "desk-mac", closed)
		r.Cwd = ""
		return r
	}
	named := mcpserver.SessionRow("s-named", "", "desk-mac", false)
	named.Cwd = "/other"
	m := &sentBox{}
	s := findServer(t, m, []model.SessionRow{
		bare("s-gone", true), bare("s-stranger", false), named,
	})
	_, _, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: "s-gone", Text: "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "session s-gone ended")
	assert.Contains(t, err.Error(), "No open session on that machine has the same folder or name.")
	assert.NotContains(t, err.Error(), "s-stranger", "an empty name or folder is not a match")
}

// An open session the runner cannot reach is refused with the runner's reason
// and is not called ended.
func TestSendSessionMessage_UndeliverableTargetNamesTheReason(t *testing.T) {
	stuck := mcpserver.SessionRow("s-stuck", "review", "desk-mac", false)
	stuck.DeliveryProblem, stuck.LastEventAt = "its thread does not open", utc.Now()
	m := &sentBox{}
	s := findServer(t, m, []model.SessionRow{stuck, mcpserver.SessionRow("s-live", "review", "desk-mac", false)})
	_, _, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: "s-stuck", Text: "x"})
	require.Error(t, err)
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "is open but cannot take messages: its thread does not open.")
	assert.NotContains(t, err.Error(), "ended")
	assert.Contains(t, err.Error(), "s-live")
	assert.Empty(t, m.to)
}

// One late round of the runner's listing refuses nothing: the session is open
// and the message waits for the next round.
func TestSendSessionMessage_LateListingIsNotRefused(t *testing.T) {
	late := mcpserver.SessionRow("s-late", "review", "desk-mac", false)
	seen := utc.Now().Add(-45 * time.Second)
	late.ChannelSeenAt = &seen
	m := &sentBox{}
	s := findServer(t, m, []model.SessionRow{late, mcpserver.SessionRow("s-live", "review", "desk-mac", false)})
	_, _, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: "s-late", Text: "x"})
	require.NoError(t, err)
	assert.Equal(t, []string{"s-late"}, m.to)
}

// A target that is not closed but that no runner lists any more is refused
// with the same alternatives, and so is an ended session older than the
// listed week.
func TestSendSessionMessage_StaleOrOldTargetRefusedWithAlternatives(t *testing.T) {
	stale := mcpserver.SessionRow("s-stale", "review", "desk-mac", false)
	long := utc.Now().Add(-10 * time.Minute)
	stale.ChannelSeenAt = &long
	old := mcpserver.SessionRow("s-old", "review", "desk-mac", true)
	m := &sentBox{}
	s := findServer(t, m, []model.SessionRow{stale, mcpserver.SessionRow("s-live", "review", "desk-mac", false)}, old)
	for _, id := range []string{"s-stale", "s-old"} {
		_, _, err := mcpserver.SendSessionMessage(s, mcpserver.CtxOf("tok"), nil, mcpserver.SendSessionMessageIn{SessionID: id, Text: "x"})
		require.Error(t, err, id)
		assert.Equal(t, 409, errx.HTTPStatus(err), id)
		assert.Contains(t, err.Error(), "s-live", id)
		assert.NotContains(t, err.Error(), "\"s-stale", id)
		if id == "s-stale" {
			assert.Contains(t, err.Error(), "has been silent for 10 min")
			assert.NotContains(t, err.Error(), "instead", "do not replace a session that may work")
			assert.NotContains(t, err.Error(), "ended", "nobody knows that")
		}
	}
	assert.Empty(t, m.to)
}
