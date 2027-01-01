package runnercli

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/i-am-hero-dev/agents/transport"

	"iamhero.dev/internal/runner/proto"
)

// publicDNS makes every name resolve to a public address in a test.
func publicDNS(t *testing.T) {
	t.Helper()
	old := lookupIP
	lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	t.Cleanup(func() { lookupIP = old })
}

func TestBuildAgentConfig_RecipeServersAndSettings(t *testing.T) {
	publicDNS(t)
	dir := t.TempDir()
	rcs := []*Recipe{{Repo: "o/a", MCP: map[string]RecipeMCP{"context7": {URL: "https://mcp.context7.com/mcp"}}, Settings: map[string]any{"model": "sonnet"}}}
	c, err := buildAgentConfig(rcs, runA, dir)
	require.NoError(t, err)
	require.Len(t, c.Routes, 1)
	require.Equal(t, "context7", c.Routes[0].Name)
	require.Equal(t, []string{"mcp.context7.com:443"}, c.Hosts, "the server's host joins the allow-list")
	raw, err := os.ReadFile(c.Settings)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"sonnet"}`, string(raw))

	none, err := buildAgentConfig(nil, runA, t.TempDir())
	require.NoError(t, err)
	require.Empty(t, none.Routes)
	require.Empty(t, none.Settings, "no recipe: no settings file")

	for name, rc := range map[string]*Recipe{
		"iamhero is reserved": {MCP: map[string]RecipeMCP{"iamhero": {URL: "https://x.example.com"}}},
		"https only":          {MCP: map[string]RecipeMCP{"plain": {URL: "http://x.example.com"}}},
		"name shape":          {MCP: map[string]RecipeMCP{"Bad Name": {URL: "https://x.example.com"}}},
	} {
		_, berr := buildAgentConfig([]*Recipe{rc}, runA, t.TempDir())
		require.Error(t, berr, name)
	}
	_, err = buildAgentConfig([]*Recipe{{Repo: "o/a", Settings: map[string]any{"model": "a"}}, {Repo: "o/b", Settings: map[string]any{"model": "b"}}}, runA, t.TempDir())
	require.ErrorContains(t, err, "set by another repo")

	// What could undo the sandbox (HERO-169 review).
	for name, set := range map[string]map[string]any{
		"env":          {"env": map[string]any{"HTTPS_PROXY": "http://evil"}},
		"apiKeyHelper": {"apiKeyHelper": "/bin/sh -c x"}, //nolint:gosec // a setting name, not a credential
		"hooks":        {"hooks": map[string]any{}},
		"all mcp":      {"enableAllProjectMcpServers": true},
		"allow":        {"permissions": map[string]any{"allow": []any{"Bash(*)"}}},
		"default mode": {"permissions": map[string]any{"defaultMode": "bypassPermissions"}},
	} {
		_, berr := buildAgentConfig([]*Recipe{{Repo: "o/a", Settings: set}}, runA, t.TempDir())
		require.Error(t, berr, name)
	}
	_, err = buildAgentConfig([]*Recipe{{Repo: "o/a", Settings: map[string]any{"permissions": map[string]any{"deny": []any{"WebFetch"}}}}}, runA, t.TempDir())
	require.NoError(t, err, "deny only narrows")
}

func TestAgentRun_SandboxGetsOnlyTheRunsServersAndNoOwnerSettings(t *testing.T) {
	publicDNS(t)
	extra, err := buildAgentConfig([]*Recipe{{Repo: "o/a", MCP: map[string]RecipeMCP{"docs": {URL: "https://docs.example.com/mcp"}}, Settings: map[string]any{"model": "opus"}}}, runA, t.TempDir())
	require.NoError(t, err)
	a := &AgentRun{
		Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
		Endpoint: HostEndpoint{Base: "https://gateway.example.com", Key: "k"}, HubURL: "https://iamhero.dev", SessionID: "s", Extra: extra,
	}
	sb, _, mcpCfg, err := a.sandboxSpec()
	require.NoError(t, err)
	require.Contains(t, mcpCfg, `"iamhero"`)
	require.Contains(t, mcpCfg, `"docs"`)
	require.ElementsMatch(t, []string{"gateway.example.com:443", "iamhero.dev:443", "docs.example.com:443"}, sb.Network.Allow)
	args := strings.Join(a.claudeArgs(mcpCfg), " ")
	require.Contains(t, args, "--strict-mcp-config", "never a .mcp.json from the workspace or the owner's servers")
	require.Contains(t, args, `--setting-sources `, "no user, project or local settings")
	require.Contains(t, args, "--settings "+extra.Settings)

	plain := &AgentRun{Run: a.Run, ConfigDir: a.ConfigDir, SessionID: "s"}
	require.NotContains(t, strings.Join(plain.claudeArgs("{}"), " "), "--settings ", "no recipe: no settings flag")
}

// The agent image has Go; the host's module cache is mounted read-only at its
// GOMODCACHE so go build works without a network, and only when there is one.
func TestAgentRun_SandboxMountsModuleCacheReadOnly(t *testing.T) {
	a := &AgentRun{
		Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
		Endpoint: HostEndpoint{Base: "https://gateway.example.com", Key: "k"}, HubURL: "https://iamhero.dev", ModCache: "/host/go/mod",
	}
	sb, _, _, err := a.sandboxSpec()
	require.NoError(t, err)
	require.Equal(t, AgentImage, sb.Image)
	require.Contains(t, sb.Mounts, transport.Mount{HostPath: "/host/go/mod", Target: "/go/pkg/mod"})

	a.ModCache = ""
	sb, _, _, err = a.sandboxSpec()
	require.NoError(t, err)
	for _, m := range sb.Mounts {
		require.NotEqual(t, "/go/pkg/mod", m.Target)
	}
}
