package mcpserver_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// noneUsed are the settings of an orchestrator that uses no session.
func noneUsed(t *testing.T) *mocks.Orchestrators {
	m := mocks.NewOrchestrators(t)
	m.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().ReviewSessions(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().OpenSessions(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return m
}

// linked are two open sessions that are both still linked to one task.
func linked(task bson.ObjectID) []eventmodel.SessionRow {
	seen := utc.Now()
	rows := make([]eventmodel.SessionRow, 0, 2)
	for id, caller := range map[string]string{"a": "tok#7-1-1", "b": "tok#7-1-2"} {
		rows = append(rows, eventmodel.SessionRow{ProjectsKnown: true, Session: eventmodel.Session{
			SessionID: id, Name: "session " + id, TaskID: &task, ChannelSeenAt: &seen, LastEventAt: seen, MCPCallers: []string{caller},
		}})
	}
	slices.SortFunc(rows, func(a, b eventmodel.SessionRow) int { return strings.Compare(a.SessionID, b.SessionID) })
	return rows
}

// A session that the owner took off the list still hears about the task it holds.
// Its link to the task is no proof of that: it stays when the claim is over.
func TestSendSessionMessage_ALinkToTheTaskIsNoClaim(t *testing.T) {
	const holderB, noneFits = `Sessions it may write to: b "session b".`, "Sessions it may write to: none."
	until := func(d time.Duration, actorID string) *taskmodel.Claim {
		return &taskmodel.Claim{ActorID: actorID, ExpiresAt: utc.Now().Add(d)}
	}
	for name, c := range map[string]struct {
		claim *taskmodel.Claim
		fits  string // what the refusal names, "" when the message goes out
	}{
		"holds it":                    {until(time.Hour, "tok#7-1-1"), ""},
		"holds it by its session id":  {until(time.Hour, "tok#a"), ""},
		"its claim ran out":           {until(-time.Second, "tok#7-1-1"), noneFits},
		"another session took it":     {until(time.Hour, "tok#7-1-2"), holderB},
		"the other one's ran out too": {until(-time.Second, "tok#7-1-2"), noneFits},
		"nobody holds it":             {nil, noneFits},
	} {
		t.Run(name, func(t *testing.T) {
			tk, sent := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Claim: c.claim}, &sentBox{}
			s := mcpserver.Bare(&mcpserver.Config{
				Sessions: mcpserver.SessionsOf(t, linked(tk.ID)), Tasks: mcpserver.OneTask(t, tk), SessionMessages: messengerOf(t, sent),
			}).SetOrchestrators(noneUsed(t))
			_, _, err := mcpserver.SendSessionMessage(s, mcpserver.OrchestratorCtx(), nil, mcpserver.SendSessionMessageIn{TaskKey: tk.Key, SessionID: "a", Text: "go on"})
			if c.fits == "" {
				require.NoError(t, err)
				require.Len(t, sent.to, 1)
				return
			}
			require.ErrorContains(t, err, "does not hold DEMO-1; nothing was sent. "+c.fits)
			require.Empty(t, sent.to)
		})
	}
}
