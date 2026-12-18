package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// HandsOn is one hands-on run: Claude in a herdr workspace of its own on
// the owner's machine, with the owner's own Claude login (HERO-159).
type HandsOn struct {
	Herdr     *Herdr
	Run       *proto.Run
	Folder    string
	SessionID string
	// Poll is how often herdr is asked for the agent's state.
	Poll time.Duration
	// Untrusted: the folder was written by an agent (a take-over): claude
	// loads only the owner's user settings, not the folder's (HERO-206).
	Untrusted bool
	// LoginDir is the Claude config folder the session starts on (the
	// login picked for this start, else the runner's default); "" = leave
	// the environment as it is.
	LoginDir string
	// Ship gets a screenshot of the agent's terminal each poll, for the
	// task page's log tail (HERO-167); nil = none.
	Ship *LogShipper

	mu       sync.Mutex
	status   string
	space    string
	terminal string
	changed  chan struct{}
}

// Changed fires (one pending signal at most) when the agent starts or stops
// waiting for the owner, so the loop reports it at once instead of at the
// next heartbeat tick, up to Beat (20 s) later (HERO-218).
func (h *HandsOn) Changed() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.changed == nil {
		h.changed = make(chan struct{}, 1)
	}
	return h.changed
}

// Waiting reports whether herdr sees the agent at a question or approval.
func (h *HandsOn) Waiting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status == "blocked"
}

// Start opens a herdr space named after the task in the run folder with
// Claude in it; done fires when Claude is gone (the owner quit it or closed
// the space), stop closes the space.
func (h *HandsOn) Start(ctx context.Context) (done <-chan error, stop func(), err error) {
	if h.Run.ResumeSession != "" && !sessionRe.MatchString(h.Run.ResumeSession) {
		return nil, nil, fmt.Errorf("session id %q is not a uuid", h.Run.ResumeSession)
	}
	argv := []string{"claude"}
	if h.Run.ResumeSession != "" {
		argv = append(argv, "--resume", h.Run.ResumeSession)
	} else {
		argv = append(argv, "--session-id", h.SessionID)
	}
	// default: claude asks the owner before it writes outside the run
	// folder (and before any risky tool), whatever defaultMode the owner's
	// settings set (bypassPermissions would skip that) (HERO-159 review).
	argv = append(argv, "--disallowedTools", "Bash(git clone:*)", "--permission-mode", "default")
	if h.Untrusted {
		argv = append(argv, "--setting-sources", "user")
	}
	if h.LoginDir != "" {
		argv = append(loginArgv(h.LoginDir, homeDir()), argv...)
	}
	rawArgv, err := json.Marshal(argv)
	if err != nil {
		return nil, nil, err
	}
	args := []string{"herdr-app", "do", "space.new", "--name", h.Run.TaskKey, "--folder", h.Folder, "--argv", string(rawArgv), "--focus", "false"}
	// The task prompt is herdr's first message, typed in once claude is
	// ready. A resumed session gets none: the owner goes on.
	if h.Run.ResumeSession == "" {
		args = append(args, "--task", handsOnPrompt(h.Run, h.Folder))
	}
	var created struct{ Space, Terminal string }
	if err = h.Herdr.call(ctx, &created, args...); err != nil {
		return nil, nil, fmt.Errorf("herdr could not open a space for the run (is herdr open on this machine?): %w", err)
	}
	if created.Space == "" || created.Terminal == "" {
		return nil, nil, errors.New("herdr opened no space for the run")
	}
	h.mu.Lock()
	h.space, h.terminal = created.Space, created.Terminal
	h.mu.Unlock()
	ch := make(chan error, 1)
	fctx, fcancel := context.WithCancel(ctx)
	go h.follow(fctx, ch)
	// Stop ends the follow first, so the run ends even when herdr cannot
	// close the space (else watch would wait on done forever).
	return ch, func() { fcancel(); h.close(context.WithoutCancel(ctx)) }, nil
}

// maxHerdrFailures is how many herdr errors in a row end the follow.
const maxHerdrFailures = 10

// follow asks hc for the terminal's state until Claude is gone: the
// terminal finished or was removed, or Claude ran and its shell is back.
func (h *HandsOn) follow(ctx context.Context, done chan<- error) {
	every := h.Poll
	if every == 0 {
		every = 3 * time.Second
	}
	failures, seen := 0, false
	for {
		var t hcTerminal
		err := h.Herdr.call(ctx, &t, "hc", "get", h.terminal, "--json")
		switch {
		case isKind(err, "not_found"), err == nil && (t.State != "live" || (seen && !t.claudeRuns())):
			h.close(context.WithoutCancel(ctx))
			done <- nil
			return
		case err == nil:
			failures = 0
			seen = seen || t.claudeRuns()
			status := "working"
			if t.blocked() {
				status = "blocked"
			}
			h.setStatus(status)
			h.snapshot(ctx)
		case ctx.Err() == nil:
			if failures++; failures >= maxHerdrFailures {
				h.close(context.WithoutCancel(ctx))
				done <- fmt.Errorf("herdr does not answer about the run's terminal: %w", err)
				return
			}
		}
		select {
		case <-ctx.Done():
			done <- ctx.Err()
			return
		case <-time.After(every):
		}
	}
}

// readLines is how many lines of history above the screen a snapshot reads.
const readLines = 150

// snapshot reads the terminal's screen and history (`hc read`) and gives it
// to the log shipper as the newest screen. A failed read is skipped: the
// next poll reads again, and the log is not worth ending the run over.
func (h *HandsOn) snapshot(ctx context.Context) {
	if h.Ship == nil {
		return
	}
	var out struct{ Text string }
	if err := h.Herdr.call(ctx, &out, "hc", "read", h.terminal, "--json", "--lines", strconv.Itoa(readLines)); err != nil {
		if ctx.Err() == nil && h.Ship.Log != nil {
			h.Ship.Log.Debug("read the terminal for the run log", zap.Error(err))
		}
		return
	}
	h.Ship.Snapshot(cleanScreen(out.Text))
}

// setStatus stores herdr's state of the agent and, when "waiting for the
// owner" flipped, wakes whoever listens on Changed.
func (h *HandsOn) setStatus(status string) {
	h.mu.Lock()
	flipped := (h.status == "blocked") != (status == "blocked")
	h.status = status
	ch := h.changed
	h.mu.Unlock()
	if flipped && ch != nil {
		select {
		case ch <- struct{}{}:
		default: // one signal is already waiting
		}
	}
}

// close closes the run's space once (a stopped run, or the shell left
// after the owner quit Claude); its terminals end with it.
func (h *HandsOn) close(ctx context.Context) {
	h.mu.Lock()
	sp := h.space
	h.space = ""
	h.mu.Unlock()
	if sp == "" {
		return
	}
	if err := h.Herdr.call(ctx, nil, "herdr-app", "do", "space.close", "--id", sp, "--confirmed", "true"); err != nil {
		h.mu.Lock()
		h.status = "close failed: " + err.Error()
		h.mu.Unlock()
	}
}

// handsOnUntrusted says whether claude must ignore the folder's own
// settings (HERO-263). A repo run works in a worktree of hero/<TASK>, a
// non-default branch that earlier agent runs may have committed to: its
// .claude/settings.json can carry hooks and MCP servers that would run with
// the owner's login the moment claude starts. Only the owner's user settings
// load there. A take-over continues an agent's folder, the same. A scratch
// run has no repo and no project settings to protect against.
func handsOnUntrusted(r *proto.Run) bool { return r.TakeOver || len(r.Repos) > 0 }

// handsOnPrompt starts the interactive session on the task.
func handsOnPrompt(r *proto.Run, folder string) string {
	// A scratch run has no repository: no worktree, no branch, no pull request.
	if len(r.Repos) == 0 {
		return fmt.Sprintf(`You are working on the iamhero task %[1]s: %[2]s, in %[3]s (a scratch folder, not a git repository).
The owner can watch this terminal and type here; ask them when something is unclear.
Use the iamhero MCP tools: get_task {"task_key":"%[1]s","comments":true}, claim_task, then do the work. Put any result files in this folder; nothing is pushed and no pull request is opened. Report with report_progress (state "working"); do not move the task to review yourself.`, r.TaskKey, quoteTitle(r.Title), folder)
	}
	return fmt.Sprintf(`You are working on the iamhero task %[1]s: %[2]s, in %[3]s (git worktree on branch hero/%[1]s).
The owner can watch this terminal and type here; ask them when something is unclear.
Use the iamhero MCP tools: get_task {"task_key":"%[1]s","comments":true}, claim_task, then do the work and commit on this branch. Do not push: when you exit, the runner opens the pull request. Report with report_progress (state "working"); do not move the task to review yourself.`, r.TaskKey, quoteTitle(r.Title), folder)
}
