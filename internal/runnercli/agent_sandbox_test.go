package runnercli

import (
	"runtime"
	"testing"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// The box runs in Docker unless the config asks for Apple container, and
// with Docker the forwards go to the Mac through host.docker.internal: the
// services listen on the Mac's 127.0.0.1, which inside the gateway would be
// the gateway itself.
func TestAgentRun_SandboxRuntime(t *testing.T) {
	a := &AgentRun{
		Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
		Endpoint: HostEndpoint{Base: "https://gateway.example.com", Key: "k"}, HubURL: "https://iamhero.dev",
		Runtime: (&Config{}).SandboxRuntime(),
	}
	a.Extra.Forwards = []transport.TCPForward{{Name: "mongo", Port: 27017, Target: "127.0.0.1:55013"}}

	box, _, err := a.sandbox()
	require.NoError(t, err)
	d, ok := box.(transport.DockerSandbox)
	require.True(t, ok, "default runtime is Docker, got %T", box)
	require.Equal(t, []transport.TCPForward{{Name: "mongo", Port: 27017, Target: "host.docker.internal:55013"}}, d.Forwards)
	require.Equal(t, "127.0.0.1:55013", a.Extra.Forwards[0].Target, "the run's own list is not changed")

	a.Runtime = (&Config{AgentSandbox: "apple"}).SandboxRuntime()
	box, _, err = a.sandbox()
	require.NoError(t, err)
	ap, ok := box.(transport.AppleSandbox)
	require.True(t, ok, "agentSandbox apple, got %T", box)
	require.Equal(t, "127.0.0.1:55013", ap.Forwards[0].Target)
}

// On Linux the folders of a run belong to the runner's user alone.
func TestAgentRun_SandboxUser(t *testing.T) {
	user, err := boxUser("linux", "1005:1006")
	require.NoError(t, err)
	require.Equal(t, "1005:1006", user)
	_, err = boxUser("linux", "0:0")
	require.ErrorContains(t, err, "run the runner as an ordinary user")
	user, err = boxUser("darwin", "0:0")
	require.NoError(t, err)
	require.Empty(t, user, "the default of the library")

	a := &AgentRun{Run: &proto.Run{ID: "run"}, HubURL: "https://hub.example.com", Workspace: t.TempDir(), ConfigDir: t.TempDir(), Endpoint: HostEndpoint{Base: "https://model.example.com", Key: "invented-key"}}
	sb, _, _, err := a.sandboxSpec()
	require.NoError(t, err)
	user, err = boxUser(runtime.GOOS, hostUser())
	require.NoError(t, err)
	require.Equal(t, user, sb.User)
}

// Only an orchestrator starts often enough with the same beginning to pay for an
// hour in the model's cache.
func TestAgentRun_SandboxCachesForAnOrchestrator(t *testing.T) {
	for _, orchestrator := range []bool{true, false} {
		a := &AgentRun{Run: &proto.Run{ID: "run", Orchestrator: orchestrator}, HubURL: "https://hub.example.com", Workspace: t.TempDir(), ConfigDir: t.TempDir(), Endpoint: HostEndpoint{Base: "https://model.example.com", Key: "invented-key"}}
		sb, _, _, err := a.sandboxSpec()
		require.NoError(t, err)
		if orchestrator {
			require.Subset(t, sb.Env, orchestratorCache)
		} else {
			require.NotContains(t, sb.Env, orchestratorCache[0])
		}
	}
}

// Also the session that stays: each kind of orchestrator run has its tools at once.
func TestAgentRun_SandboxGivesAnOrchestratorItsToolsAtOnce(t *testing.T) {
	for _, run := range []proto.Run{{Orchestrator: true}, {Orchestrator: true, Stay: true}, {Stay: true}, {}} {
		run.ID = "run"
		a := &AgentRun{Run: &run, HubURL: "https://hub.example.com", Workspace: t.TempDir(), ConfigDir: t.TempDir(), Endpoint: HostEndpoint{Base: "https://model.example.com", Key: "invented-key"}}
		sb, _, _, err := a.sandboxSpec()
		require.NoError(t, err)
		if run.Orchestrator {
			require.Contains(t, sb.Env, "ENABLE_TOOL_SEARCH=false")
		} else {
			require.NotContains(t, sb.Env, "ENABLE_TOOL_SEARCH=false")
		}
	}
}
