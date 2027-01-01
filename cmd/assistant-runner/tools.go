package main

import (
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/runner"

	"iamhero.dev/internal/assistant/protocol"
)

// turnSetup is how one turn runs the CLI: the runner options plus the
// per-run argv and permission mode (HERO-137).
type turnSetup struct {
	opts  []runner.Option
	extra []string
	mode  string // --permission-mode; "" = CLI default
}

// noUserSettings keeps settings files (which may allow or bypass more)
// out of the turn: only the flags below decide what the model may do.
var noUserSettings = []string{"--setting-sources", ""}

// setupTurn locks the model down to the iamhero MCP tools. A turn without
// files gets no built-in tool at all (runner.WithToolLockdown). A turn
// with files also gets Read, and only for this turn's attachments folder:
// permissions are enforced (no --dangerously-skip-permissions), so a Read
// of any other path, e.g. /proc/self/environ, is denied by the CLI.
func setupTurn(in *protocol.RunRequest, dir string) turnSetup {
	base := []runner.Option{
		runner.WithTimeout(maxTurnTime),
		runner.WithMaxTurns(20),
		runner.WithAPIRetries(3), // a bad key or outage fails in seconds, not minutes
	}
	if in.Model != "" {
		base = append(base, runner.WithModel(in.Model))
	}
	if in.MaxBudgetUSD != "" {
		base = append(base, runner.WithMaxBudgetUSD(in.MaxBudgetUSD))
	}
	if len(in.Files) == 0 {
		return turnSetup{opts: append(base, runner.WithToolLockdown("iamhero")), extra: noUserSettings}
	}
	att := filepath.Join(dir, "attachments")
	base = append(base,
		runner.WithSkipPermissions(false),
		// "//abs/path/**" is the CLI's rule syntax for an absolute path.
		runner.WithAllowedTools(toolPrefix+"*", "Read(/"+att+"/**)"),
	)
	extra := append([]string{"--tools", "Read", "--strict-mcp-config"}, noUserSettings...)
	return turnSetup{opts: base, extra: extra, mode: "default"}
}

// maxTurnTime bounds one turn.
const maxTurnTime = 4 * time.Minute
