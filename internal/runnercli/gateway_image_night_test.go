//go:build night

package runnercli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/proto"
)

// Use a unique tag so a real cold start never deletes an installed image.
func TestGatewayColdStart(t *testing.T) {
	rt := os.Getenv("IAMHERO_TEST_GATEWAY")
	if rt != SandboxApple && rt != SandboxDocker {
		t.Skip("set IAMHERO_TEST_GATEWAY to docker or apple")
	}
	defer zap.ReplaceGlobals(zaptest.NewLogger(t))()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	id := bson.NewObjectID().Hex()
	tag := "agents/gateway:test-" + id
	tool := gatewayTool(rt)
	require.False(t, gatewayPresent(ctx, tool, tag))
	a := AgentRun{Runtime: rt, DataDir: t.TempDir(), ConfigDir: t.TempDir(), Workspace: t.TempDir(), Run: &proto.Run{ID: id, MCPToken: "fixture"}, Endpoint: HostEndpoint{Base: "https://proxy.golang.org", Key: "fixture"}, HubURL: "https://proxy.golang.org"}
	box, _, err := a.sandbox()
	require.NoError(t, err)
	switch b := box.(type) {
	case transport.DockerSandbox:
		b.GatewayImage = tag
		box = b
	case transport.AppleSandbox:
		b.GatewayImage = tag
		box = b
	default:
		t.Fatal("wrong runtime")
	}
	require.NoError(t, a.startSandbox(ctx, box, tag))
	defer func() {
		out, e := exec.CommandContext(ctx, tool, "image", "rm", tag).CombinedOutput()
		require.NoError(t, e, string(out))
	}()
	defer func() { require.NoError(t, box.Down(ctx)) }()
	require.True(t, gatewayPresent(ctx, tool, tag))
	name := agentName(id) + "-gw"
	eventually(t, func() bool {
		out, e := exec.CommandContext(ctx, tool, "logs", name).CombinedOutput()
		return e == nil && strings.Contains(string(out), "gateway listening")
	}, 15*time.Second, 300*time.Millisecond)
}
