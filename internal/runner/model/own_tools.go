package model

import (
	"encoding/json"
	"slices"
	"strings"
)

// ownServer is iamhero's MCP server as an agent sees it. The runner lets no
// other server take that name.
const ownServer = "mcp__iamhero__"

// askTool asks the owner. It can also store a decision as already answered.
const askTool = ownServer + "ask_owner"

// ownToolRules allow what an unattended run needs for its own task: read,
// report and ask the owner. Tools that delete, create tasks, write the project's
// log or stop a release are not here: they follow the project's rules or ask.
var ownToolRules = ownRules("guide", "get_task", "list_tasks", "search_tasks", "get_project", "list_project_repos",
	"list_verdicts", "review_history", "wal_read", "claim_task", "release_task", "comment_task", "report_progress", "ask_owner",
	"attachment_upload_url", "attachment_download_url", "page_upload_url", "get_page_answers")

func ownRules(tools ...string) []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = Allow + " " + ownServer + t
	}
	return out
}

// IsOwnToolRule reports whether the rule is one of iamhero's own for a tool.
func IsOwnToolRule(rule, tool string) bool {
	return rule == Allow+" "+tool && slices.Contains(ownToolRules, rule)
}

// pluginServer is the same server when it comes with the Claude plugin, as on a
// person's own computer.
const pluginServer = "mcp__plugin_iamhero_iamhero__"

// OwnTool names a tool of iamhero as the rules do, wherever the server came
// from, and reports whether an agent may use it on its own.
func OwnTool(tool string) (name string, allowed bool) {
	if rest, ok := strings.CutPrefix(tool, pluginServer); ok {
		tool = ownServer + rest
	}
	return tool, IsOwnToolRule(Allow+" "+tool, tool)
}

// NeedsPerson reports whether no rule may allow the call: a run that writes
// down an answer of the owner, whom it cannot have talked to, would decide for
// them. What two models agreed on, with both positions, is not such an answer:
// iamhero checks the positions and stores it under their names. Input that cannot be read is not allowed either.
func NeedsPerson(tool string, input []byte) bool {
	if tool != askTool {
		return false
	}
	var in struct {
		Questions []json.RawMessage `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return true
	}
	return slices.ContainsFunc(in.Questions, answersForOwner)
}

// answersForOwner reports whether the question carries an answer without the
// positions of two models.
func answersForOwner(question json.RawMessage) bool {
	var q struct {
		Answer json.RawMessage `json:"answer"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(question, &q) != nil || json.Unmarshal(question, &fields) != nil {
		return true
	}
	if a := strings.TrimSpace(string(q.Answer)); a == "" || a == `""` || a == "null" {
		return false
	}
	// A key in other letters may be read differently by the server.
	for key := range fields {
		if key != "positions" && strings.EqualFold(key, "positions") {
			return true
		}
	}
	var positions []json.RawMessage
	return json.Unmarshal(fields["positions"], &positions) != nil || len(positions) != 2
}

// WholeServer turns a pattern that names an MCP server without a tool
// ("mcp__acme") into one for all its tools. Agents read it that way, so a deny
// written like this must not match nothing.
func WholeServer(pattern string) string {
	name, isMCP := strings.CutPrefix(pattern, "mcp__")
	if !isMCP || name == "" || strings.Contains(name, "__") || strings.ContainsAny(name, "*(") {
		return pattern
	}
	return pattern + "__*"
}
