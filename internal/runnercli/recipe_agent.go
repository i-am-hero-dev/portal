package runnercli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/i-am-hero-dev/agents/transport"
)

// RecipeMCP is an MCP server a recipe gives the agent of an auto run
// (HERO-169): an https URL, reached through the run's gateway. No secrets
// (run secrets are HERO-166): the gateway sends only a run-id header.
type RecipeMCP struct {
	URL string `yaml:"url"`
}

// mcpNameRe is the server name the gateway accepts; "iamhero" is the run's
// own task-scoped server and cannot be replaced.
var mcpNameRe = regexp.MustCompile(`^[a-z0-9-]{1,36}$`)

// agentConfig is what the recipes of a run give its agent: extra MCP
// servers (gateway routes plus their hosts for the allow-list) and the
// settings file path ("" = none).
type agentConfig struct {
	Routes   []transport.MCPServer
	Hosts    []string
	Settings string
	// Forwards are the recipe's test services (HERO-203).
	Forwards []transport.TCPForward
	// BrowserNote tells the agent about the browser check (HERO-303).
	BrowserNote string
	// SkillNote tells the agent about the run's skills (HERO-314).
	SkillNote string
	// BranchNote says what the runner could not merge (branch_main.go).
	BranchNote string
}

// buildAgentConfig merges the recipes' mcp and settings. A server name used
// twice, "iamhero", or a non-https URL is refused; settings of several
// repos are merged key by key (a key set twice is refused).
//
// Settings pass an allow-list only (allowedSettings): env, apiKeyHelper,
// hooks, MCP switches and permission grants could undo the sandbox's
// limits. The file goes to settingsDir (next to, not inside, the run's
// writable claude config), which the VM mounts read-only (HERO-169 review).
func buildAgentConfig(rcs []*Recipe, runID, settingsDir string) (agentConfig, error) {
	var out agentConfig
	seen := map[string]bool{"iamhero": true}
	settings := map[string]any{}
	for _, rc := range rcs {
		names := make([]string, 0, len(rc.MCP))
		for n := range rc.MCP {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if !mcpNameRe.MatchString(n) || seen[n] {
				return out, fmt.Errorf("%s recipe: MCP server name %q is taken or not [a-z0-9-]", rc.Repo, n)
			}
			seen[n] = true
			if err := checkMCPURL(rc.MCP[n].URL); err != nil {
				return out, fmt.Errorf("%s recipe: MCP server %q: %w", rc.Repo, n, err)
			}
			out.Routes = append(out.Routes, transport.MCPServer{Name: n, URL: rc.MCP[n].URL, Header: "X-Iamhero-Run", Value: runID})
			out.Hosts = append(out.Hosts, hostPort(rc.MCP[n].URL))
		}
		for k, v := range rc.Settings {
			if err := allowedSetting(k, v); err != nil {
				return out, fmt.Errorf("%s recipe: %w", rc.Repo, err)
			}
			if _, dup := settings[k]; dup {
				return out, fmt.Errorf("%s recipe: setting %q is set by another repo too", rc.Repo, k)
			}
			settings[k] = v
		}
	}
	if len(settings) > 0 {
		b, err := json.Marshal(settings)
		if err != nil {
			return out, fmt.Errorf("recipe settings: %w", err)
		}
		out.Settings = filepath.Join(settingsDir, "run-settings.json")
		if err := os.MkdirAll(settingsDir, 0o700); err != nil {
			return out, err
		}
		if err := os.WriteFile(out.Settings, b, 0o600); err != nil {
			return out, fmt.Errorf("write run settings: %w", err)
		}
	}
	return out, nil
}
