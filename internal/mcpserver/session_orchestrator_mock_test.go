package mcpserver_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmocks "iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
)

// orchestratorRig is the project rig with these orchestrator runs of DEMO, the newest first.
func orchestratorRig(t *testing.T, runs ...*runnermodel.Run) (*projectRig, *[]orchestrator.Letter) {
	r := newProjectRig(t)
	hosted := agentmocks.NewHostedRuns(t)
	hosted.EXPECT().RecentHosted(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(hostedRuns(runs)).Maybe()
	r.cfg.HostedRuns = hosted
	letters := &[]orchestrator.Letter{}
	o := mocks.NewOrchestrators(t)
	o.EXPECT().Tell(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, l *orchestrator.Letter) (*orchestrator.Posted, error) {
		*letters = append(*letters, *l)
		return &orchestrator.Posted{ID: bson.NewObjectID()}, nil
	}).Maybe()
	r.orchestrators = o
	r.s = mcpserver.Bare(&r.cfg).SetOrchestrators(o)
	return r, letters
}

func orchestratorRun(session string, state string) *runnermodel.Run {
	return &runnermodel.Run{ID: bson.NewObjectID(), SessionID: session, State: state, Orchestrator: &runnermodel.OrchestratorJob{ProjectKey: "DEMO"}}
}

func TestListSessions_ShowsTheLiveOrchestrator(t *testing.T) {
	r, _ := orchestratorRig(t, orchestratorRun("o2", runnermodel.RunRunning), orchestratorRun("o1", runnermodel.RunCleaned))
	_, out, err := mcpserver.ListSessions(r.s, context.Background(), nil, mcpserver.ListSessionsIn{ProjectKey: "DEMO"})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 3)
	assert.Equal(t, "o2", out.Sessions[0].SessionID)
	assert.True(t, out.Sessions[0].Orchestrator)
	assert.False(t, out.Sessions[1].Orchestrator)
}

func TestSendSessionMessage_ToTheOrchestrator(t *testing.T) {
	ctx := context.Background()
	for name, in := range map[string]mcpserver.SendSessionMessageIn{
		"by its id":                {SessionID: "o2"},
		"by the id of an old one":  {SessionID: "o1", ProjectKey: "DEMO"},
		"by name and task":         {To: &mcpserver.SessionFilter{Query: "orchestrator"}, TaskKey: "DEMO-1"},
		"by name, from a session":  {To: &mcpserver.SessionFilter{Query: "Orchestrator"}, FromSessionID: "d1"},
		"by name with the project": {To: &mcpserver.SessionFilter{Query: "orchestrator"}, ProjectKey: "demo"},
	} {
		t.Run(name, func(t *testing.T) {
			r, letters := orchestratorRig(t, orchestratorRun("o2", runnermodel.RunRunning), orchestratorRun("o1", runnermodel.RunCleaned))
			in.Text = "look"
			_, out, err := mcpserver.SendSessionMessage(r.s, ctx, nil, in)
			require.NoError(t, err)
			assert.Equal(t, "queued", out.Status)
			require.Len(t, *letters, 1)
			assert.Equal(t, orchestrator.Letter{ProjectID: r.demo.ID, FromSession: in.FromSessionID, Text: "look"}, (*letters)[0])
			assert.Empty(t, r.msgs.to, "nothing for a session")
		})
	}
}

func TestSendSessionMessage_ToTheOrchestratorKeepsTheProjectRules(t *testing.T) {
	for name, in := range map[string]mcpserver.SendSessionMessageIn{
		"about another project":     {SessionID: "o1", ProjectKey: "FILM", Text: "look"},
		"a task of another in text": {SessionID: "o1", Text: "FILM-1 is stuck"},
		"from another project":      {SessionID: "o1", FromSessionID: "f1", Text: "look"},
	} {
		r, letters := orchestratorRig(t, orchestratorRun("o1", runnermodel.RunRunning))
		_, _, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, in)
		require.ErrorContains(t, err, "nothing was sent", name)
		assert.Empty(t, *letters, name)
	}
}

// By id the runs that are over are all read: many others can have come after a replaced one.
func TestSendSessionMessage_ToAReplacedOrchestratorReadsAllRuns(t *testing.T) {
	r, _ := orchestratorRig(t)
	hosted := agentmocks.NewHostedRuns(t)
	hosted.EXPECT().RecentHosted(mock.Anything, "", mock.Anything, mock.Anything, int64(0)).
		Return([]*runnermodel.Run{orchestratorRun("o1", runnermodel.RunCleaned)}, nil).Once()
	r.cfg.HostedRuns = hosted
	r.s = mcpserver.Bare(&r.cfg).SetOrchestrators(r.orchestrators)
	_, out, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, mcpserver.SendSessionMessageIn{SessionID: "o1", Text: "look"})
	require.NoError(t, err)
	assert.Equal(t, "queued", out.Status)
}

// With no session of it live the message still reaches the orchestrator: it wakes it.
func TestSendSessionMessage_ToAnOrchestratorWithoutASession(t *testing.T) {
	r, letters := orchestratorRig(t)
	orchestratorOf(r, true)
	_, out, err := mcpserver.SendSessionMessage(r.s, aliceOwns(), nil,
		mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Query: "orchestrator"}, ProjectKey: "DEMO", Text: "look"})
	require.NoError(t, err)
	assert.Equal(t, "orchestrator of DEMO", out.SessionID)
	assert.Len(t, *letters, 1)
}

// hostedRuns answers like the storage does for the runs of the caller.
func hostedRuns(runs []*runnermodel.Run) func(context.Context, string, time.Time, time.Time, int64) ([]*runnermodel.Run, error) {
	return func(context.Context, string, time.Time, time.Time, int64) ([]*runnermodel.Run, error) {
		return slices.Clone(runs), nil
	}
}
