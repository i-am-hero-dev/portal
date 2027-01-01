package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// aliceOwns is a call for alice in the tenant of a team.
func aliceOwns() context.Context {
	return actor.WithOwner(tenant.Set(context.Background(), "team"), "alice")
}

// orchestratorOf has the orchestrator of DEMO take letters of the caller or not.
func orchestratorOf(r *projectRig, takes bool) {
	r.orchestrators.(*mocks.Orchestrators).EXPECT().TakesLetters(mock.Anything, r.demo.ID).Return(takes, nil).Maybe()
}

// Between two sessions of the orchestrator the query with its project still means it: an
// ordinary session of that name gets nothing, unless the orchestrator takes no message of
// the caller.
func TestSendSessionMessage_TheProjectQueryIsTheOrchestrators(t *testing.T) {
	alice := aliceOwns()
	for name, tc := range map[string]struct {
		takes bool
	}{"on and the caller's": {true}, "off or another person's": {false}} {
		r, letters := orchestratorRig(t)
		r.rows[0].Name = "orchestrator"
		orchestratorOf(r, tc.takes)
		out, err := toOrchestrator(r, alice, mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Query: "orchestrator"}, ProjectKey: "DEMO"})
		require.NoError(t, err, name)
		if tc.takes {
			assert.Equal(t, "orchestrator of DEMO", out.SessionID, name)
			assert.Len(t, *letters, 1, name)
			continue
		}
		assert.Equal(t, r.rows[0].SessionID, out.SessionID, name)
		assert.Empty(t, *letters, name)
	}
}

func TestSendSessionMessage_AMachineWithoutTheOrchestratorIsRefused(t *testing.T) {
	r, letters := orchestratorRig(t)
	orchestratorOf(r, true)
	_, err := toOrchestrator(r, aliceOwns(),
		mcpserver.SendSessionMessageIn{To: &mcpserver.SessionFilter{Query: "orchestrator", Machine: "elsewhere"}, ProjectKey: "DEMO"})
	require.ErrorContains(t, err, "no live session on that machine")
	assert.Empty(t, *letters)
}
