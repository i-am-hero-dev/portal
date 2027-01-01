package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"iamhero.dev/internal/runnercli"
	"iamhero.dev/internal/testshell"
)

// command is one `iamhero <name> …` entry. The table below is both the
// dispatcher and the help text, so a command cannot exist without a line
// in `iamhero` usage, and the usage cannot list a command that is gone.
type command struct {
	name  string
	args  string // shown after the name in the usage line
	help  string
	nargs func(n int) bool // accepted count of arguments after the name
	run   func(ctx context.Context, args []string, w io.Writer) int
}

func exactly(k int) func(int) bool { return func(n int) bool { return n == k } }

func between(lo, hi int) func(int) bool { return func(n int) bool { return n >= lo && n <= hi } }

// errUsage makes run print the usage and exit 2.
var errUsage = errors.New("usage")

// commandList lists every command (a func, not a var: the entries call
// exit, which prints the usage built from this list). They used to sit under `iamhero runner …`;
// that prefix is still accepted (see run), because launchd and systemd on
// machines installed before keep running `iamhero runner serve`.
func commandList() []command {
	return []command{
		{
			"login", "[hub-url]", "get this machine's hook token by a code confirmed in the browser", between(0, 1),
			func(ctx context.Context, a []string, w io.Writer) int { return exit(loginCmd(ctx, a, w)) },
		},
		{
			"connect", "<hub-url>", "pair this machine as a runner (once)", exactly(1),
			func(ctx context.Context, a []string, w io.Writer) int {
				_, err := runnercli.Connect(ctx, w, a[0], runnercli.NewSecretStore())
				return exit(err)
			},
		},
		{
			"approval", "<run> <epoch> <session> [<handle> allow|deny]", "list or answer this runner's pending approvals through the hub", func(n int) bool { return n == 3 || n == 5 }, sessionApproval,
		},
		{
			"permission-judge", "<socket>", "Claude Code hook of a session the runner opened: ask its judge (the runner sets it)", exactly(1),
			func(ctx context.Context, a []string, w io.Writer) int {
				return exit(runnercli.PermissionJudge(ctx, a[0], os.Stdin, w))
			},
		},
		{
			"doctor", "", "check the machine", exactly(0),
			func(ctx context.Context, _ []string, w io.Writer) int { return doctor(ctx, w) },
		},
		{
			"serve", "", "stay online: runs, messages to sessions (launchd/systemd runs this)", exactly(0),
			func(ctx context.Context, _ []string, _ io.Writer) int { return serveExit(serve(ctx)) },
		},
		{
			"reload-agent", "<latest start, unix time>", "macOS: load the installed agent again as a standard job (serve starts this by itself)", exactly(1),
			func(_ context.Context, a []string, _ io.Writer) int { return exit(runnercli.ReloadAgent(a[0])) },
		},
		{
			"keep", "-dir <directory> [options] -- <agent> [args...]", "run a keeper for a runner-hosted agent", func(n int) bool { return n > 0 },
			keepCommand,
		},
		{
			testshell.Name, "<job> <command>", "the process above the command of a test job (the runner starts it)", between(2, 3),
			func(_ context.Context, a []string, _ io.Writer) int { return exit(testshell.Run(a)) },
		},
		{
			"install", "", "install the launchd agent (macOS) / systemd user service (Linux)", exactly(0),
			func(_ context.Context, _ []string, w io.Writer) int { return exit(install(w)) },
		},
		{
			"uninstall", "", "remove it", exactly(0),
			func(_ context.Context, _ []string, w io.Writer) int {
				p, err := runnercli.Uninstall()
				if err == nil {
					fmt.Fprintln(w, "removed", p)
				}
				return exit(err)
			},
		},
		{
			"version", "", "print the version (short commit)", exactly(0),
			func(_ context.Context, _ []string, w io.Writer) int {
				_, err := fmt.Fprintln(w, runnerVersion())
				return exit(err)
			},
		},
		{
			"folders", "", "list run folders and their state", exactly(0),
			func(ctx context.Context, _ []string, w io.Writer) int {
				return exit(withWorkspace(func(ws *runnercli.Workspace) error { return ws.List(ctx, w) }))
			},
		},
		{
			"rm", "<path> [--discard]", "remove a run folder (refuses live or dirty ones)", between(1, 2),
			func(ctx context.Context, a []string, w io.Writer) int {
				if len(a) == 2 && a[1] != "--discard" {
					return exit(errUsage)
				}
				return exit(withWorkspace(func(ws *runnercli.Workspace) error { return ws.Remove(ctx, w, a[0], len(a) == 2) }))
			},
		},
		{
			"endpoint", "set --base <url> | show | clear", "model endpoint of this machine (key on stdin)", between(1, 3),
			func(_ context.Context, a []string, w io.Writer) int { return exit(endpointCmd(a, w)) },
		},
		{
			"repo", "add <checkout> | list", "bind a local checkout to its repo (from origin) / show bound repos", between(1, 2),
			func(ctx context.Context, a []string, w io.Writer) int { return exit(repoCmd(ctx, a, w)) },
		},
		{
			"profile", "add <folder> --name <name> | remove <name> | default <name|-> | list", "name a Claude config folder (a login) so the runner reports it, and pick the one sessions start on by default; paths stay on this machine", between(1, 4),
			func(_ context.Context, a []string, w io.Writer) int { return exit(profileCmd(a, w)) },
		},
		{
			"hook", "", "Claude Code hook (claude runs it per event, payload on stdin)", exactly(0),
			// A hook must never fail the session: hookCmd always returns 0.
			func(ctx context.Context, _ []string, _ io.Writer) int { return hookCmd(ctx) },
		},
		{
			"channel", "", "Claude Code channel (claude starts it over stdio; optional fallback)", exactly(0),
			func(ctx context.Context, _ []string, _ io.Writer) int { return exit(channelCmd(ctx)) },
		},
		{
			"codex", "on [dir...] | off | status | all", "let the runner bring Hero messages to Codex threads open on this machine (dirs: only threads in those folders; all: lift that limit)", between(1, 16),
			func(_ context.Context, a []string, w io.Writer) int { return exit(codexCmd(a, w)) },
		},
		{
			"pi", "install [--force] | uninstall [--force] | status | allow [dir] | disallow [dir]", "install the Pi extension and choose the folders whose Pi sessions the runner serves", between(1, 2),
			func(_ context.Context, a []string, w io.Writer) int { return exit(piCmd(a, w)) },
		},
		{
			"setup", "allowlist [--check]", "allow the iamhero channel in Claude Code managed settings (sudo; --check: exit 0 when allowed)", between(1, 2),
			func(_ context.Context, a []string, w io.Writer) int {
				switch {
				case len(a) == 1 && a[0] == "allowlist":
					return exit(setupAllowlistCmd(w))
				case len(a) == 2 && a[0] == "allowlist" && a[1] == "--check":
					return setupAllowlistCheck(w)
				}
				return exit(errUsage)
			},
		},
	}
}

// usageText is the help printed for no or a wrong command.
func usageText() string {
	left := func(c command) string {
		if c.args == "" {
			return "iamhero " + c.name
		}
		return "iamhero " + c.name + " " + c.args
	}
	width := 0
	for _, c := range commandList() {
		width = max(width, len(left(c)))
	}
	var b strings.Builder
	b.WriteString("usage:\n")
	for _, c := range commandList() {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, left(c), c.help)
	}
	b.WriteString(`(the older form "iamhero runner <command>" still works)
(self-update: set "noUpdate": true in ~/.config/iamhero/runner.json to stay on this binary)
`)
	return b.String()
}

// serveExit maps serve's result to the exit code launchd/systemd act on.
func serveExit(err error) int {
	if errors.Is(err, runnercli.ErrRestart) {
		return runnercli.RestartExitCode // launchd restarts a non-zero exit, on the new binary
	}
	return exit(err)
}
