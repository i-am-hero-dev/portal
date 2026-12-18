package hookcli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// sessionIDRE is what a session id written for the channel may look like;
// the channel ignores anything else.
var sessionIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

// maxAncestors bounds the walk up from the hook to the claude process.
const maxAncestors = 6

// procInfo returns the command name and parent pid of a process; ok is false
// when it cannot be read. A variable so tests can fake the process tree.
var procInfo = func(pid int) (comm string, ppid int, ok bool) {
	out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // pid is an int
	if err != nil {
		return "", 0, false
	}
	f := strings.Fields(string(bytes.TrimSpace(out)))
	if len(f) < 2 {
		return "", 0, false
	}
	pp, err := strconv.Atoi(f[0])
	if err != nil {
		return "", 0, false
	}
	return strings.Join(f[1:], " "), pp, true
}

// RecordSessionForChannel writes the current session id to
// <stateDir>/claude-<pid>.session, where pid is the nearest ancestor process
// named `claude`. The iamhero channel (a child of that same process) re-reads
// the file on every poll, so it follows /clear and resume, which start a new
// session id inside the same process. Only SessionStart and UserPromptSubmit
// carry it. startPid is where the walk begins (the hook's parent).
func RecordSessionForChannel(stateDir string, startPid int, payload []byte) {
	data, ok := decodeObject(payload)
	if !ok {
		return
	}
	event, _ := data["hook_event_name"].(string)
	sid, _ := data["session_id"].(string)
	if (event != "SessionStart" && event != "UserPromptSubmit") || !sessionIDRE.MatchString(sid) {
		return
	}
	pid := startPid
	for i := 0; i < maxAncestors; i++ {
		if pid <= 1 {
			return
		}
		comm, ppid, ok := procInfo(pid)
		if !ok {
			return
		}
		if filepath.Base(comm) == "claude" {
			// Best effort: without the file the channel keeps its start id.
			_ = os.WriteFile(filepath.Join(stateDir, "claude-"+strconv.Itoa(pid)+".session"), []byte(sid+"\n"), 0o600)
			return
		}
		pid = ppid
	}
}
