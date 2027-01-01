package handlers

import (
	"strings"

	"iamhero.dev/internal/apitoken/model"
)

// MachineHeader is the optional request header an MCP or API client sets to
// say which computer it runs on (the Claude Code hook already sends the same
// header with its events). Set it in the client's MCP config, e.g.
// `claude mcp add ... --header "X-Machine: worklaptop"`.
const MachineHeader = "X-Machine"

// maxMachineLen bounds the machine label shown in the activity.
const maxMachineLen = 40

// actorName is the display name stored with everything a token does
// (comments, claims, status changes, history): the token's name, its key id,
// and the machine when the client sent one. Several computers often use
// tokens with the same name ("MCP · Claude Code"), and without the key and
// the machine the owner cannot tell which one acted.
// Example: "MCP · Claude Code (iamhero) · key 3f9a1c @ worklaptop".
// In a shared tenant the other members read it too, so the key's name and the
// machine are left out: "a member's agent · key 3f9a1c".
func actorName(tok *model.Token, machineHeader string) string {
	name := tok.NameForTeam() + " · key " + tok.KeyID()
	if m := cleanMachine(machineHeader); m != "" && !tok.InSharedTenant() {
		name += " @ " + m
	}
	return name
}

// cleanMachine keeps a header value only when it is a plain label: letters,
// digits, dot, dash and underscore, at most 40 characters. Anything else is
// dropped (not repaired), because it lands in every activity line of the
// task and is written by the client.
func cleanMachine(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > maxMachineLen {
		return ""
	}
	for _, r := range v {
		ok := r == '.' || r == '-' || r == '_' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return ""
		}
	}
	return v
}

// SessionHeader is the optional header a client sends to tell apart its
// parallel sessions that share one token. The iamhero plugin's MCP
// headersHelper sends a stable value per running Claude Code process.
// Without it two sessions on one key were one holder: either could take
// over or release the other's claim, and the owner saw one agent where
// there were two.
const SessionHeader = "X-Iamhero-Session"

// actorID is the token id, plus "#<session>" when the client named its
// session. Claims match on the actor id, so each session holds its own;
// ClearClaimsOfActors frees every session of an ended run's token.
func actorID(tok *model.Token, sessionHeader string) string {
	if s := cleanMachine(sessionHeader); s != "" {
		return tok.ID.Hex() + "#" + s
	}
	return tok.ID.Hex()
}

// sessionSuffix shows the session in the actor's name, so the task page
// and list_tasks name two sessions of one key apart.
func sessionSuffix(sessionHeader string) string {
	if s := cleanMachine(sessionHeader); s != "" {
		return " · session " + s
	}
	return ""
}
