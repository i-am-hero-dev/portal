package hookcli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

const (
	// parentsEnv hands the hook's parent processes to the detached child,
	// which has lost them.
	parentsEnv = "IAMHERO_HOOK_PARENTS"
	// mcpHeadersTimeout bounds the header script; it only reads the process list.
	mcpHeadersTimeout = 2 * time.Second
	// psTimeout bounds the one process lookup Claude Code waits for.
	psTimeout = 500 * time.Millisecond
)

// parentPIDs are the parent of the hook and the parent's parent. Claude Code
// starts a hook itself or through a shell; the shell is gone soon after the
// hook ends, so the process above it is remembered too. Above claude itself
// nothing is: when it has exited by the time its name is looked up, what is found
// above it can be another session, whose tool started this one.
func parentPIDs(timeout time.Duration) []string {
	parent := strconv.Itoa(os.Getppid())
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=,tty=,comm=", "-p", parent).Output() //nolint:gosec // a number
	if err != nil {
		return []string{parent}
	}
	return withShellParent(parent, string(out))
}

// hookShells are the shells that Claude Code may run a hook through.
var hookShells = []string{"sh", "bash", "dash", "zsh", "ksh", "fish"}

// withShellParent adds the parent of a process when ps says that it is a shell.
func withShellParent(pid, ps string) []string {
	p, ok := parseProc(ps)
	if !ok || !slices.Contains(hookShells, p.name) {
		return []string{pid}
	}
	return []string{pid, strconv.Itoa(p.ppid)}
}

// mcpSession is the X-Iamhero-Session value the plugin sends with the MCP
// calls of the claude process at or above one of the pids. With it the hub can
// tell that a call comes from this session. The plugin's own script answers,
// so there is one place that makes the value. "" when it cannot be known in time.
func mcpSession(ctx context.Context, timeout time.Duration, pluginRoot string, pids []string) string {
	if pluginRoot == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, pid := range pids {
		cmd := exec.CommandContext(ctx, filepath.Join(pluginRoot, "scripts", "mcp-headers")) //nolint:gosec // the plugin that runs this hook
		cmd.Env = append(os.Environ(), "IAMHERO_SESSION_FROM_PID="+pid)
		out, err := cmd.Output()
		if err != nil {
			continue
		}
		// The output holds the token too: only the session is read.
		var h struct {
			Session string `json:"X-Iamhero-Session"`
		}
		if json.Unmarshal(out, &h) == nil && h.Session != "" {
			return h.Session
		}
	}
	return ""
}
