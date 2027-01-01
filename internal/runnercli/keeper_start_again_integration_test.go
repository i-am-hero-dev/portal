//go:build night

package runnercli

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// slowStartAgent does not answer the first time it is started.
var slowStartAgent = strings.Replace(listeningAgent, "while IFS=", `if ! [ -e "$AGENT_LOG.deaf" ]; then touch "$AGENT_LOG.deaf"; cat > /dev/null; exit 0; fi
while IFS=`, 1)

// A real keeper and an agent that does not get ready in time.
func TestStart_AnAgentThatDoesNotAnswerIsStartedAgain(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, slowStartAgent, true, func(e *sendEnv) {
		e.tune = func(c *client.SessionConfig) { c.ControlTimeout = 3 * time.Second }
	})
	require.Equal(t, 2, strings.Count(e.log(), "START "))
	require.Equal(t, 1, e.messages("hello"), "it was given its task once")
	r := e.fresh()
	require.Equal(t, model.RunRunning, r.State)
	require.Contains(t, e.log(), "--session-id "+r.SessionID, "the hub follows the second session")
}

// The hub stores the first confirmation of the lease, and its answer is lost on
// the way. The session starts all the same, once.
func TestStart_LostConfirmationOfTheLease(t *testing.T) {
	t.Parallel()
	var lost atomic.Bool
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.reported = func(sent *proto.Report, _ string) bool {
			confirms := sent.State == model.RunPreparing && sent.KeeperSession && sent.SessionID == ""
			return confirms && lost.CompareAndSwap(false, true)
		}
	})
	require.True(t, lost.Load())
	require.Equal(t, 1, strings.Count(e.log(), "START "))
	require.Equal(t, 1, e.messages("hello"), "it was given its task once")
	require.Equal(t, model.RunRunning, e.fresh().State)
}

// The hub stores the first "running" of the session, and its answer is lost.
func TestStart_LostAnswerToTheFirstRunning(t *testing.T) {
	t.Parallel()
	var lost atomic.Bool
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) {
		e.reported = func(sent *proto.Report, _ string) bool {
			return sent.State == model.RunRunning && lost.CompareAndSwap(false, true)
		}
	})
	require.True(t, lost.Load())
	require.Equal(t, 1, strings.Count(e.log(), "START "))
	require.Equal(t, 1, e.messages("hello"), "it was given its task once")
	require.Equal(t, model.RunRunning, e.fresh().State)
}
