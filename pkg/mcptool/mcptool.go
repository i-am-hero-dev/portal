// Package mcptool recognises iamhero's MCP tools in the tool names Claude
// Code reports to hooks. Claude Code names a tool mcp__<server>__<tool>, and
// the server part depends on how iamhero was added: "iamhero" when the MCP
// server was configured by hand, "plugin_iamhero_iamhero" when it came with
// the Claude Code plugin. Code that reacts to claim_task or release_task must
// accept both, or a session that uses the plugin is never linked to its task.
package mcptool

import "strings"

const prefix = "mcp__"

// IsIamhero reports whether tool is iamhero's MCP tool short ("claim_task"),
// under either server name.
func IsIamhero(tool, short string) bool {
	rest, ok := strings.CutPrefix(tool, prefix)
	if !ok {
		return false
	}
	server, ok := strings.CutSuffix(rest, "__"+short)
	if !ok {
		return false
	}
	// "plugin_<plugin>_<server>": the plugin and its server are both iamhero.
	return server == "iamhero" || server == "plugin_iamhero_iamhero"
}
