package runnercli

import (
	"context"
	"net"
	"path/filepath"
	"strings"

	"github.com/tggo/claude-agent-go/transport"
)

// Where the agent's box runs. Docker is the default: the agent shares the
// Docker VM's memory with the test services, one pool instead of a second
// Apple VM that holds its 4 GB from the start and gets swapped out on a
// busy Mac. Apple `container` stays selectable (agentSandbox: "apple") to
// roll back without a new release.
const (
	SandboxDocker = "docker"
	SandboxApple  = "apple"
)

// dockerHostAlias is how a container in Docker Desktop reaches the Mac:
// test services publish their ports on the Mac's 127.0.0.1 and the gateway
// dials them through this name.
const dockerHostAlias = "host.docker.internal"

// agentBox is what Start needs from a sandbox: the transport claude runs
// through, plus making and removing the network and gateway around it.
type agentBox interface {
	transport.Transport
	Up(ctx context.Context) error
	Down(ctx context.Context) error
}

// sandbox builds the run's box on the configured runtime. The gateway runs
// with PublicOnly: it dials MCP hosts itself, so the dialled address is
// checked there, where a host name that resolves to an internal address after
// the URL was validated (DNS rebinding) is caught.
func (a *AgentRun) sandbox() (agentBox, string, error) {
	sb, routes, mcpCfg, err := a.sandboxSpec()
	if err != nil {
		return nil, "", err
	}
	if a.Runtime == SandboxApple {
		return transport.AppleSandbox{Sandbox: sb, Routes: routes, Forwards: a.Extra.Forwards, GatewayImage: GatewayImage, GatewayPublicOnly: true}, mcpCfg, nil
	}
	return transport.DockerSandbox{Sandbox: sb, Routes: routes, Forwards: dockerForwards(a.Extra.Forwards), GatewayImage: GatewayImage, GatewayPublicOnly: true}, mcpCfg, nil
}

// dockerForwards points every forward at the Mac through Docker Desktop:
// setup lists them on 127.0.0.1 (the address the services listen on), which
// inside the gateway container would be the gateway itself.
func dockerForwards(fs []transport.TCPForward) []transport.TCPForward {
	out := make([]transport.TCPForward, 0, len(fs))
	for _, f := range fs {
		if _, port, err := net.SplitHostPort(f.Target); err == nil {
			f.Target = net.JoinHostPort(dockerHostAlias, port)
		}
		out = append(out, f)
	}
	return out
}

// sandboxSpec is the part of the box both runtimes share: the gateway
// routes (model endpoint and MCP, with their secrets kept in the gateway),
// the mounts and the allow-list.
func (a *AgentRun) sandboxSpec() (transport.Sandbox, []transport.GatewayRoute, string, error) {
	servers := append([]transport.MCPServer{{
		Name: "iamhero", URL: strings.TrimRight(a.HubURL, "/") + "/mcp", Value: "Bearer " + a.Run.MCPToken,
	}}, a.Extra.Routes...)
	routes, mcpCfg, err := transport.MCPRoutes(servers...)
	if err != nil {
		return transport.Sandbox{}, nil, "", err
	}
	routes = append(routes, transport.GatewayRoute{
		Name: "anthropic", Upstream: a.Endpoint.Base, Header: "Authorization", Value: "Bearer " + a.Endpoint.Key,
	})
	mounts := []transport.Mount{{HostPath: a.ConfigDir, Writable: true}}
	if a.Extra.Settings != "" {
		// Read-only: the agent cannot rewrite its own settings mid-run.
		mounts = append(mounts, transport.Mount{HostPath: filepath.Dir(a.Extra.Settings)})
	}
	for _, o := range a.Objects {
		mounts = append(mounts, transport.Mount{HostPath: o})
	}
	if a.ModCache != "" {
		// Read-only and at the image's GOMODCACHE: the box cannot fetch
		// modules (GOPROXY=off), so go build uses the host's cache.
		mounts = append(mounts, transport.Mount{HostPath: a.ModCache, Target: agentModCache})
	}
	env := agentEnv(a.ConfigDir)
	if a.GoCache != "" {
		mounts = append(mounts, transport.Mount{HostPath: a.GoCache, Target: agentGoCache, Writable: true})
		env = append(env, "GOCACHE="+agentGoCache+"/build", "GOTMPDIR="+agentGoCache+"/tmp")
	}
	sb := transport.Sandbox{
		Name:      agentName(a.Run.ID),
		Image:     AgentImage,
		Workspace: transport.Workspace{HostPath: a.Workspace},
		Mounts:    mounts,
		// The allow-list holds only the two hosts the routes go to (the
		// library needs at least one); without the keys the gateway adds,
		// a direct call to either gets nowhere.
		Network: transport.Network{Mode: transport.NetAllow, Allow: append([]string{hostPort(a.Endpoint.Base), hostPort(a.HubURL)}, a.Extra.Hosts...)},
		Env:     env,
	}
	return sb, routes, mcpCfg, nil
}
