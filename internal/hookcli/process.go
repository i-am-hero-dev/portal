package hookcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// processTimeout bounds one look at the process list. It runs in the detached
// child, so Claude Code does not wait for it.
const processTimeout = 2 * time.Second

// proc is one line of ps.
type proc struct {
	ppid int
	tty  string // "ttys011", "" for none
	name string // the program without its folder
}

// readProc reads one process; ok is false when it is gone. A variable so tests
// can fake the process tree.
var readProc = func(ctx context.Context, pid int) (proc, bool) {
	ctx, cancel := context.WithTimeout(ctx, processTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=,tty=,comm=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // pid is an int
	if err != nil {
		return proc{}, false
	}
	return parseProc(string(out))
}

func parseProc(line string) (proc, bool) {
	f := strings.Fields(line)
	if len(f) < 3 {
		return proc{}, false
	}
	ppid, err := strconv.Atoi(f[0])
	if err != nil {
		return proc{}, false
	}
	p := proc{ppid: ppid, tty: f[1], name: filepath.Base(strings.Join(f[2:], " "))}
	if strings.Trim(p.tty, "?-") == "" { // "??" on macOS, "?" on Linux
		p.tty = ""
	}
	p.name = strings.TrimPrefix(p.name, "-") // a login shell is "-zsh"
	return p, true
}

// terminalID is what the number of a Herdr terminal may look like: the page
// puts it into a command to copy.
var terminalID = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)

// sessionProcess says where the claude process at or above one of the pids
// runs: its pid, its terminal and the program that started it, so the owner can
// find a session that no tab shows. Nil when there is no such process.
func sessionProcess(ctx context.Context, pids []string) map[string]any {
	for _, s := range pids {
		pid, err := strconv.Atoi(s)
		if err != nil {
			continue
		}
		for range maxAncestors {
			if pid <= 1 {
				break
			}
			p, ok := readProc(ctx, pid)
			if !ok {
				break
			}
			if p.name == "claude" {
				return describeProcess(ctx, pid, p)
			}
			pid = p.ppid
		}
	}
	return nil
}

func describeProcess(ctx context.Context, pid int, p proc) map[string]any {
	out := map[string]any{"pid": pid, "tty": p.tty, "app": os.Getenv("TERM_PROGRAM")}
	if parent, ok := readProc(ctx, p.ppid); ok {
		out["parent"] = parent.name
	}
	if id := os.Getenv("HC_TERMINAL_ID"); terminalID.MatchString(id) {
		out["herdr"] = id
	}
	return out
}
