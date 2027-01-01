package runnercli

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// The same URL is trusted only when it comes from local runner configuration.
func TestAgentRun_SandboxGatewayIsPublicOnly(t *testing.T) {
	t.Setenv("IAMHERO_RUNNER_TOKEN_FILE", filepath.Join(t.TempDir(), "token"))
	const base = "https://model.example.com"
	require.NoError(t, SetHostEndpoint(io.Discard, base, strings.NewReader("test-credential")))
	for _, rt := range []string{SandboxApple, SandboxDocker} {
		for _, local := range []bool{true, false} {
			r := &proto.Run{ID: runA, MCPToken: "ihrt_x"}
			if !local {
				r.EndpointBase = base
				r.EndpointKey = "test-credential"
			}
			ep, err := new(Loop).endpoint(r)
			require.NoError(t, err)
			a := &AgentRun{Run: r, Workspace: t.TempDir(), ConfigDir: t.TempDir(), Endpoint: ep, HubURL: "https://hub.example.com", Runtime: rt}
			a.Extra.Routes = []transport.MCPServer{{Name: "extra", URL: base + "/mcp", Value: "Bearer fixture"}}
			box, _, err := a.sandbox()
			require.NoError(t, err)
			var routes []transport.GatewayRoute
			switch b := box.(type) {
			case transport.AppleSandbox:
				if local {
					require.Equal(t, hostPort(a.HubURL), b.Sandbox.Network.Allow[0])
				}
				assert.True(t, b.GatewayPublicOnly, rt)
				assert.Equal(t, GatewayImage, b.GatewayImage)
				routes = b.Routes
			case transport.DockerSandbox:
				assert.True(t, b.GatewayPublicOnly, rt)
				assert.Equal(t, GatewayImage, b.GatewayImage)
				routes = b.Routes
			default:
				t.Fatalf("unexpected sandbox type %T", box)
			}
			require.Len(t, routes, 3)
			pins := map[string]bool{}
			for _, route := range routes {
				pins[route.Name] = route.PinUpstream
			}
			assert.Equal(t, map[string]bool{"anthropic": local, "mcp-iamhero": false, "mcp-extra": false}, pins, rt)
		}
	}
}
