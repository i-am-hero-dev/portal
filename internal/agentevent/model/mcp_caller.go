package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"iamhero.dev/pkg/actor"
)

// mcpName is X-Iamhero-Session as the plugin builds it: a hash of the host
// name, the pid of the claude process, and a mark of when that process
// started. Process ids are used again, so a name without the mark (an older
// plugin) says nothing about which process it was.
var mcpName = regexp.MustCompile(`^[0-9]+-[0-9]+-[0-9]+$`)

// MCPCaller returns the actor id of an MCP call, "<token id>#<name>", when it
// says for certain which claude process made it, else "". The server knows the
// token part from the token itself; only the name is the client's word.
func MCPCaller(actorID string) string {
	token, name, _ := strings.Cut(actorID, "#")
	if token == "" || !mcpName.MatchString(name) {
		return ""
	}
	return actorID
}

// CallerHost is the hash of the machine name in an MCPCaller id.
func CallerHost(caller string) string {
	_, name, _ := strings.Cut(caller, "#")
	host, _, _ := strings.Cut(name, "-")
	return host
}

// CallerPID is the process id in an MCPCaller id, 0 when there is none.
func CallerPID(caller string) int {
	_, name, _ := strings.Cut(caller, "#")
	_, rest, _ := strings.Cut(name, "-")
	digits, _, _ := strings.Cut(rest, "-")
	pid, err := strconv.Atoi(digits)
	if err != nil {
		return 0
	}
	return pid
}

// MadeBy reports whether an MCP call of that actor id comes from this session:
// the same token and the same claude process. false also when either side did
// not say.
func (s *Session) MadeBy(actorID string) bool {
	return actorID != "" && slices.Contains(s.MCPCallers, actorID)
}

// Holds reports whether a claim taken by that actor id is this session's. A
// client that names its session by the session id holds "<token>#<session
// id>"; Claude Code holds the name of its MCP calls, also one from before its
// plugin added the start mark. false when the session never said its name.
func (s *Session) Holds(actorID string) bool {
	if _, name, ok := strings.Cut(actorID, "#"); ok && name != "" && name == s.SessionID {
		return true
	}
	return slices.ContainsFunc(s.MCPCallers, func(c string) bool { return actor.Holds(c, actorID) })
}
