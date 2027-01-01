//go:build night

package runnercli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
)

// An address inside another Docker network cannot be reached: the agent does not
// start, with that reason. An endpoint that answers lets it start.
func TestSandbox_ANetworkOverTheEndpoint(t *testing.T) {
	t.Parallel()
	dockertool.SkipIfUnavailable(t)
	docker := func(args ...string) string {
		out, err := exec.Command("docker", args...).CombinedOutput() //nolint:noctx,gosec // also runs in a cleanup, on names of this test
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	image, id := agentImageFor(t, "#!/bin/sh\nsleep 5\nexit 1\n"), uniqueRunID(t)
	name := checkPrefix + id
	server := docker("run", "-d", "--name", name+"-model", "--entrypoint", "sh", image, "-c",
		"nc -lk -p 80 -e true")
	t.Cleanup(func() { docker("rm", "-f", server) })
	address := docker("inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", server)

	box := func(endpoint string) (*AgentRun, transport.DockerSandbox) {
		a := &AgentRun{
			Run: &proto.Run{ID: bson.NewObjectID().Hex()}, HubURL: "https://hub.example.com", Runtime: SandboxDocker, image: image,
			Workspace: t.TempDir(), ConfigDir: t.TempDir(), DataDir: t.TempDir(), Log: zaptest.NewLogger(t),
			Endpoint: HostEndpoint{Base: endpoint, Key: "invented-key", local: true},
		}
		b, _, err := a.sandbox()
		require.NoError(t, err)
		return a, b.(transport.DockerSandbox)
	}
	down := func(d transport.DockerSandbox) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		require.NoError(t, d.Down(ctx))
	}

	a, d := box("http://" + address)
	t.Cleanup(func() { down(d) })
	require.NoError(t, a.startSandbox(t.Context(), d, GatewayImage))
	subnet := docker("network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}} {{.Internal}}", d.Sandbox.Name+"-net")
	require.Regexp(t, `^10\.2(2[4-9]|3\d)\.\d+\.0/24 true$`, subnet, "the library keeps the network that the runner made")
	if exec.Command("docker", "image", "inspect", AgentImage).Run() == nil { //nolint:noctx // a local lookup
		require.NoError(t, checkEndpointReach(t.Context(), dockerCLI, address+":80", AgentImage, a.Log))
		require.ErrorIs(t, checkEndpointReach(t.Context(), dockerCLI, address+":81", AgentImage, a.Log), errEndpointAway, "the real image has bash and no nc")
	}
	failed := &transport.ContainerExitError{Code: 1}
	require.Equal(t, error(failed), a.failedReason(t.Context(), d, failed), "the endpoint is there: another reason")

	a, _ = box("http://" + address)
	done, stop, err := a.Start(t.Context())
	require.NoError(t, err)
	t.Cleanup(stop)
	docker("kill", server)
	require.ErrorIs(t, <-done, errEndpointAway, "it went away while the agent worked")

	require.NoError(t, createNetwork(t.Context(), dockerCLI, name, nil))
	t.Cleanup(func() { docker("network", "rm", name) })
	covered := strings.TrimSuffix(docker("network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", name), "0/24") + "77"
	a, d = box("http://" + covered)
	err = a.startSandbox(t.Context(), d, GatewayImage)
	require.ErrorIs(t, err, errEndpointAway)
	require.Empty(t, docker("network", "ls", "-q", "--filter", "name="+d.Sandbox.Name), "nothing is left of the box")
}

// A hosted session whose endpoint nobody reaches: the run says so when the
// agent fails, and the next one does not start and leaves nothing.
func TestHostedSession_TheEndpointIsAway(t *testing.T) {
	t.Parallel()
	dockertool.SkipIfUnavailable(t)
	failing := strings.Replace(listeningAgent, `say '{"type":"result","subtype":"success","result":"finished"}' ;;`,
		`say '{"type":"result","subtype":"error_during_execution","is_error":true}'; exit 1 ;;`, 1)
	failing = strings.Replace(failing, "say()", "AGENT_LOG=$CLAUDE_CONFIG_DIR/agent.log\nsay()", 1)
	image := agentImageFor(t, failing)
	require.NoError(t, ensureGateway(t.Context(), SandboxDocker, t.TempDir(), GatewayImage)) // takes long the first time
	e := startSendEnv(t, failing, true, func(e *sendEnv) { e.image = image })
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	require.True(t, e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 2*time.Minute), "%s", e.log())
	require.Regexp(t, "^"+errEndpointAway.Error()+` \(.+\)$`, e.fresh().Reason)

	loop := &Loop{Hub: NewClient(e.hub, "paired"), HubURL: "https://hub.example.com", Cfg: e.cfg, Log: zaptest.NewLogger(t), Beat: time.Minute, keepers: e.pool}
	r := &proto.Run{ID: e.run.ID.Hex(), LeaseEpoch: e.run.LeaseEpoch, TaskKey: "DEMO-1", MCPToken: "invented-token", EndpointBase: "https://127.0.0.1:1", EndpointKey: "invented-key"}
	spec, _, err := loop.firstConfig(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), r, t.TempDir())
	require.ErrorIs(t, err, errEndpointAway)
	_, err = loop.hostedLaunch(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), r, spec.ID, t.TempDir())
	require.ErrorIs(t, err, errEndpointAway, "a Retry")
	out, _, err := dockerCLI(t.Context(), "network", "ls", "-q", "--filter", "name=kept-"+spec.ID)
	require.NoError(t, err)
	require.Empty(t, out)
	require.Empty(t, containers(t, "kept-"+spec.ID))

	// The endpoint answers, but the session cannot start: the box goes as well.
	r = &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 1, TaskKey: "DEMO-2", MCPToken: "invented-token", EndpointBase: "https://proxy.golang.org", EndpointKey: "invented-key"}
	marks := filepath.Join(keeperBase(e.cfg.DataDir, r.ID), marksFile)
	require.NoError(t, os.MkdirAll(filepath.Dir(marks), 0o700))
	require.NoError(t, os.WriteFile(marks, []byte("broken"), 0o600))
	before, _, err := dockerCLI(t.Context(), "network", "ls", "-q", "--filter", "label=iamhero.image="+image)
	require.NoError(t, err)
	require.ErrorContains(t, loop.createHosted(proto.WithLeaseEpoch(t.Context(), 1), r), "mark")
	after, _, err := dockerCLI(t.Context(), "network", "ls", "-q", "--filter", "label=iamhero.image="+image)
	require.NoError(t, err)
	require.Equal(t, before, after)
}
