// Package sessionrelay is the runner's delivery to open Claude Code
// sessions on this machine: it finds the live sessions, leases their
// pending iamhero messages from the hub in one request, writes each into
// the session's messaging socket and reports per message whether the
// write succeeded. Answers the sessions send back with SendMessage arrive
// on the runner's own socket and are stored as the session's replies.
//
// It replaces the per-session `iamhero channel` MCP server: one process
// per machine, nothing to start in each session.
package sessionrelay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"iamhero.dev/internal/sessionchannel"
)

// supportedPeerProtocol is the only Claude Code messaging protocol we
// write; a session that advertises another one is skipped, so its
// messages stay queued instead of being written in a format it may not
// read.
const supportedPeerProtocol = 1

// Session is one live Claude Code session we can write to.
type Session struct {
	ID     string // Claude Code session id (the hub's session id)
	PID    int
	Target sessionchannel.SocketTarget
}

// sessionFile is the part of ~/.claude/sessions/<pid>.json we read.
type sessionFile struct {
	PID                 int    `json:"pid"`
	SessionID           string `json:"sessionId"`
	PeerProtocol        int    `json:"peerProtocol"`
	MessagingSocketPath string `json:"messagingSocketPath"`
}

// Discover lists the live sessions in dir (~/.claude/sessions). A session
// counts only when its process is alive, it speaks our protocol, its
// socket is a socket owned by us and its key file has a token. The pid in
// the file name and inside the file must agree (a reused file name with
// another content is ignored). /clear and resume change the session id
// inside the same process; the file follows, so a fresh scan does too.
func Discover(dir string, alive func(pid int) bool) []Session {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Session
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSuffix(name, ".json"))
		if err != nil {
			continue
		}
		if s, ok := readSession(dir, name, pid, alive); ok {
			out = append(out, s)
		}
	}
	return out
}

func readSession(dir, name string, pid int, alive func(int) bool) (Session, bool) {
	b, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // our own ~/.claude/sessions
	if err != nil {
		return Session{}, false
	}
	var f sessionFile
	if json.Unmarshal(b, &f) != nil || f.PID != pid || f.SessionID == "" || len(f.SessionID) > 200 ||
		f.PeerProtocol != supportedPeerProtocol || f.MessagingSocketPath == "" || !alive(pid) || !ownSocket(f.MessagingSocketPath) {
		return Session{}, false
	}
	t := sessionchannel.TargetFor(dir, pid, f.MessagingSocketPath)
	if !sessionchannel.ValidToken(t.Token) {
		return Session{}, false
	}
	return Session{ID: f.SessionID, PID: pid, Target: t}, true
}

// ownSocket: the path is a unix socket owned by this user. Writing the
// token into someone else's socket would hand them the session's key.
func ownSocket(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// ProcessAlive reports whether pid is a running process we may signal,
// i.e. one of ours. EPERM (someone else's) and ESRCH (gone) are both no.
func ProcessAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}
