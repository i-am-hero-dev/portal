package sessionchannel

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// errRelayLive is the gate's answer while a runner relay serves this
// machine: the channel then leaves the queue alone.
var errRelayLive = errors.New("the runner relay delivers on this machine: channel idle")

// relayGate keeps a stdio channel quiet while `iamhero serve` relays
// messages on this machine. The relay writes into the session and checks
// that the model saw the message; a stdio push is acked by the hub at once
// and Claude Code can drop it when it lands mid-turn, so when both run the
// channel would take messages and lose some.
//
// The relay's own socket (iamhero-relay-<pid>.sock, next to the sessions'
// messaging sockets) with a living pid is the sign it runs. dir is where
// those sockets live; empty means no relay can be found.
func relayGate(dir string) func() error {
	return func() error {
		if dir == "" {
			return nil
		}
		names, err := filepath.Glob(filepath.Join(dir, "iamhero-relay-*.sock"))
		if err != nil {
			return nil //nolint:nilerr // a bad pattern means no relay found
		}
		for _, n := range names {
			pid, perr := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(n), "iamhero-relay-"), ".sock"))
			if perr == nil && pid > 0 && processAlive(pid) {
				return errRelayLive
			}
		}
		return nil
	}
}

// processAlive reports whether a process with the pid exists (signal 0).
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// messagingDir is the folder of this session's messaging socket, where a
// runner relay puts its own socket; "" when the session has none.
func messagingDir(getenv func(string) string, home string, ppid int) string {
	if p := strings.TrimSpace(getenv("CLAUDE_CODE_MESSAGING_SOCKET")); p != "" {
		return filepath.Dir(p)
	}
	info, err := readSessionInfo(filepath.Join(home, ".claude", "sessions", strconv.Itoa(ppid)+".json"))
	if err != nil || info.MessagingSocketPath == "" {
		return ""
	}
	return filepath.Dir(info.MessagingSocketPath)
}
