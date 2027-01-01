//go:build integration

package wire

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	msgmocks "iamhero.dev/internal/agentmsg/mocks"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// The waiter asks as the system, for a person: only that person's session is
// asked, and a repeated step queues one message.
func TestCodexSessions_AsksThePersonsSessionOnce(t *testing.T) {
	system := actor.Set(tenant.Set(t.Context(), "alice"), actor.Actor{ID: "reviewer", Type: actor.TypeSystem, Name: "reviewer"})
	asBob := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" && actor.OwnerOr(ctx, "") == "bob" })
	project, now := bson.NewObjectID(), func() time.Time { return noon }
	his := row("codex-his", project, 0)

	list, finder, queued := eventmocks.NewSessionList(t), msgmocks.NewSessionFinder(t), msgmocks.NewStorage(t)
	list.EXPECT().ListSessions(asBob).Return([]eventmodel.SessionRow{his}, nil).Once()
	list.EXPECT().GetSession(asBob, "codex-his").Return(&his, nil).Times(2)
	finder.EXPECT().FindSession(asBob, "codex-his").Return(&his.Session, nil).Once()
	inbox, err := msgsvc.New(msgsvc.Config{Storage: queued, Tasks: msgmocks.NewTaskReader(t), Logger: zap.NewNop(), Sessions: finder, Clock: now})
	require.NoError(t, err)
	c := &CodexSessions{List: list, Messages: inbox, Tasks: &checkDesk{}, Comments: &checkDesk{}, Now: now}

	r := &reaction.Record{OwnerID: "bob", TaskKey: "DEMO-1", ProjectID: project}
	sid, err := c.Pick(system, r)
	require.NoError(t, err)
	assert.Equal(t, "codex-his", sid)

	a := &reaction.Attempt{RunID: bson.NewObjectID(), Session: sid}
	queued.EXPECT().FindDirect(asBob, a.RunID, sid, "read it", asker).Return(nil, nil).Once()
	queued.EXPECT().Insert(asBob, mock.Anything).RunAndReturn(func(_ context.Context, m *agentmsg.Message) error {
		assert.Equal(t, a.RunID, m.ID)
		assert.Equal(t, sid, m.SessionID)
		assert.Equal(t, asker, m.By)
		queued.EXPECT().FindDirect(asBob, a.RunID, sid, "read it", asker).Return(m, nil).Once() // from now on
		return nil
	}).Once()
	for range 2 {
		lost, aerr := c.Ask(system, r, a, "read it")
		require.NoError(t, aerr)
		assert.Empty(t, lost)
	}

	queued.EXPECT().FindDirect(asBob, mock.Anything, "codex-hers", "read it", asker).Return(nil, nil).Once()
	finder.EXPECT().FindSession(asBob, "codex-hers").Return(nil, agentevent.ErrSessionNotFound).Once()
	lost, err := c.Ask(system, r, &reaction.Attempt{RunID: bson.NewObjectID(), Session: "codex-hers"}, "read it")
	require.NoError(t, err)
	assert.Equal(t, "it could not be reached", lost, "another person's session")
}
