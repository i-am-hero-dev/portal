package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"iamhero.dev/internal/logincli"
)

// piTokenFormat is what a hook token looks like; anything else is not
// written into Pi's config.
var piTokenFormat = regexp.MustCompile(`^[A-Za-z0-9_.-]{20,200}$`)

// piAgentDirs are Pi's agent folders on this machine: the default one and
// the one PI_CODING_AGENT_DIR points to (a launcher may run Pi with its
// own), each with its own mcp.json.
func piAgentDirs(home string) []string {
	dirs := []string{filepath.Join(home, ".pi", "agent")}
	if d := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); d != "" && filepath.Clean(d) != dirs[0] {
		dirs = append(dirs, filepath.Clean(d))
	}
	return dirs
}

// piMCPInstall adds the iamhero MCP server to every Pi agent folder's
// mcp.json, so Pi sessions get the iamhero tools (Pi has MCP built in).
// The token is the machine's hook token, written as the Authorization
// header: a launcher may start Pi without the user's shell environment,
// so an env-var reference would leave it signed out. The file is 0600.
// "direct" exposure declares the tools to the model under their real
// names (mcp__iamhero__claim_task), which the hook events report.
func piMCPInstall(w io.Writer, home string) error {
	// Without a token the extension still works (the runner holds its own);
	// only the MCP is skipped, with a hint.
	b, err := os.ReadFile(filepath.Join(home, ".config", "iamhero", "hook-token")) //nolint:gosec // fixed path under home
	token := ""
	if err == nil {
		token = strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
	}
	if !piTokenFormat.MatchString(token) {
		_, werr := fmt.Fprintln(w, "iamhero MCP for Pi not added: no iamhero token here (run iamhero login, then iamhero pi install again)")
		return werr
	}
	server := map[string]any{
		"url":      strings.TrimRight(piHub(), "/") + "/mcp",
		"headers":  map[string]string{"Authorization": "Bearer " + token},
		"exposure": "direct",
	}
	for _, dir := range piAgentDirs(home) {
		if err := piMCPEdit(filepath.Join(dir, "mcp.json"), server); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "iamhero MCP added to %s\n", filepath.Join(dir, "mcp.json")); err != nil {
			return err
		}
	}
	return nil
}

// piMCPUninstall removes the iamhero server from every agent folder.
func piMCPUninstall(home string) error {
	for _, dir := range piAgentDirs(home) {
		if err := piMCPEdit(filepath.Join(dir, "mcp.json"), nil); err != nil {
			return err
		}
	}
	return nil
}

// piMCPEdit sets (server != nil) or removes the "iamhero" entry of an
// mcp.json, keeping every other server and key as it was.
func piMCPEdit(path string, server map[string]any) error {
	doc := map[string]any{}
	b, err := os.ReadFile(path) //nolint:gosec // Pi's own config under home
	switch {
	case errors.Is(err, os.ErrNotExist):
		if server == nil {
			return nil
		}
	case err != nil:
		return fmt.Errorf("read %s: %w", path, err)
	default:
		if uerr := json.Unmarshal(b, &doc); uerr != nil {
			return fmt.Errorf("%s is not JSON; leaving it alone: %w", path, uerr)
		}
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	if server == nil {
		delete(servers, "iamhero")
	} else {
		servers["iamhero"] = server
	}
	doc["mcpServers"] = servers
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("agent folder: %w", err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return os.Chmod(path, 0o600) // an existing file keeps its mode on write
}

// piHub is the hub the MCP points at: IAMHERO_URL, else the default.
func piHub() string {
	if h := strings.TrimSpace(os.Getenv("IAMHERO_URL")); h != "" {
		return h
	}
	return logincli.DefaultHub
}
