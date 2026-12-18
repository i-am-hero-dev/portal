package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tggo/claude-agent-go/transport"

	"iamhero.dev/internal/runner/proto"
)

// The gateway of every run refuses non-public addresses at dial time, on both
// runtimes: the URL check at prepare time cannot see a rebinding host name.
func TestAgentRun_SandboxGatewayIsPublicOnly(t *testing.T) {
	for _, rt := range []string{SandboxApple, SandboxDocker} {
		a := &AgentRun{
			Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
			Endpoint: HostEndpoint{Base: "https://hub.example.com", Key: "k"}, HubURL: "https://hub.example.com",
			Runtime: rt,
		}
		box, _, err := a.sandbox()
		require.NoError(t, err)
		switch b := box.(type) {
		case transport.AppleSandbox:
			assert.True(t, b.GatewayPublicOnly, rt)
		case transport.DockerSandbox:
			assert.True(t, b.GatewayPublicOnly, rt)
		default:
			t.Fatalf("unexpected sandbox type %T", box)
		}
	}
}
