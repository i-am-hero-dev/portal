//go:build night

package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/dockertool"
)

// The model caches the beginning of a request. For an orchestrator that is the
// tools and the rules: nothing of the run may stand before or in them.
func TestOrchestrator_TheRulesAreTheSystemPrompt(t *testing.T) {
	t.Parallel()
	dockertool.SkipIfUnavailable(t)
	script := strings.Replace(listeningAgent, "say()", "AGENT_LOG=$CLAUDE_CONFIG_DIR/agent.log\necho \"CACHE $CLAUDE_CODE_PROMPT_CACHE_TTL $CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL\" >> \"$AGENT_LOG\"\nsay()", 1)
	image := agentImageFor(t, script)
	require.NoError(t, ensureGateway(t.Context(), SandboxDocker, t.TempDir(), GatewayImage))
	job := &model.OrchestratorJob{ProjectKey: "DEMO", Rules: "# Rules\n\nthe same rules", Prompt: "hello, DEMO-2 woke you"}
	e := startSendEnv(t, script, true, func(e *sendEnv) {
		e.image, e.job = image, job
		require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "orchestrator", Value: job}}))
	})
	log := e.log()
	require.Contains(t, log, "CACHE 1h 5m\n")
	require.Contains(t, log, "--system-prompt "+job.Rules)
	require.Equal(t, 1, strings.Count(log, job.Rules), "not in the message again: %s", log)
	require.NotContains(t, log, "--append-system-prompt")
	require.Contains(t, log, e.run.ID.Hex()+".settings/run-settings.json", "a call that got lost is asked for (lost_call.go)")
}
