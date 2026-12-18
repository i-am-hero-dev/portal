package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tggo/claude-agent-go/transport"

	"iamhero.dev/internal/runner/proto"
)

// The box runs in Docker unless the config asks for Apple container, and
// with Docker the forwards go to the Mac through host.docker.internal: the
// services listen on the Mac's 127.0.0.1, which inside the gateway would be
// the gateway itself.
func TestAgentRun_SandboxRuntime(t *testing.T) {
	a := &AgentRun{
		Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
		Endpoint: HostEndpoint{Base: "https://cerber.example.com", Key: "k"}, HubURL: "https://iamhero.dev",
		Runtime:  (&Config{}).SandboxRuntime(),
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
