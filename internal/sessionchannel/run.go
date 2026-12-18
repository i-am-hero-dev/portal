package sessionchannel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// tokenFormat is what a hook token looks like; anything else is refused
// so a stray file never ends up in a header.
var tokenFormat = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ErrNotEnabled means the session did not opt in to delivery
// (IAMHERO_CHANNEL is not 1, stdio or socket): the server stays silent.
var ErrNotEnabled = errors.New("IAMHERO_CHANNEL is not 1, stdio or socket: delivery is off for this session")

// Delivery modes, chosen by IAMHERO_CHANNEL.
const (
	// ModeStdio pushes MCP channel notifications (needs --channels and an
	// organisation that allows channels).
	ModeStdio = "stdio"
	// ModeSocket writes into the session's messaging socket, for machines
	// where the organisation's settings switch channels off.
	ModeSocket = "socket"
)

// Env is what the channel reads from its environment. Claude Code passes
// CLAUDE_CODE_SESSION_ID to the MCP servers it starts; the token and URL
// are the same ones the hook script uses.
type Env struct {
	SessionID string
	Token     string
	BaseURL   string
	// SessionFile is where the hook keeps the current session id of the
	// claude process that started us (our parent).
	SessionFile string
	// Mode is ModeStdio or ModeSocket.
	Mode string
	// Socket is where ModeSocket delivers.
	Socket SocketTarget
	// RelayDir (ModeStdio) is where a runner relay's socket would be; while
	// one lives there the channel does not poll.
	RelayDir string
}

// LoadEnv reads the environment: IAMHERO_HOOK_TOKEN or the file
// ~/.config/iamhero/hook-token, IAMHERO_URL (default https://iamhero.dev).
func LoadEnv(getenv func(string) string, home string) (Env, error) {
	e := Env{
		SessionID: strings.TrimSpace(getenv("CLAUDE_CODE_SESSION_ID")),
		Token:     strings.TrimSpace(getenv("IAMHERO_HOOK_TOKEN")),
		BaseURL:   strings.TrimRight(strings.TrimSpace(getenv("IAMHERO_URL")), "/"),
	}
	cache := strings.TrimSpace(getenv("XDG_CACHE_HOME"))
	if cache == "" {
		cache = filepath.Join(home, ".cache")
	}
	e.SessionFile = filepath.Join(cache, "iamhero-hook", fmt.Sprintf("claude-%d.session", os.Getppid()))
	if e.BaseURL == "" {
		e.BaseURL = "https://iamhero.dev"
	}
	if e.Token == "" {
		b, err := os.ReadFile(filepath.Join(home, ".config", "iamhero", "hook-token"))
		if err == nil {
			e.Token = strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
		}
	}
	switch strings.TrimSpace(getenv("IAMHERO_CHANNEL")) {
	case "1", ModeStdio:
		e.Mode = ModeStdio
	case ModeSocket:
		e.Mode = ModeSocket
	default:
		// The MCP server starts in every session with the plugin. Without an
		// explicit opt-in, polling would take messages off the queue that
		// this session cannot show (stdio) or did not ask for (socket).
		return e, ErrNotEnabled
	}
	switch {
	case e.SessionID == "":
		return e, fmt.Errorf("CLAUDE_CODE_SESSION_ID is not set (start me from claude, not by hand)")
	case !tokenFormat.MatchString(e.Token):
		return e, fmt.Errorf("no hook token: set IAMHERO_HOOK_TOKEN or write ~/.config/iamhero/hook-token")
	case !strings.HasPrefix(e.BaseURL, "https://") && !strings.HasPrefix(e.BaseURL, "http://127.0.0.1") && !strings.HasPrefix(e.BaseURL, "http://localhost"):
		return e, fmt.Errorf("IAMHERO_URL must be https:// (or http://localhost for a local hub)")
	}
	if e.Mode == ModeStdio {
		e.RelayDir = messagingDir(getenv, home, os.Getppid())
	}
	if e.Mode == ModeSocket {
		t, err := loadSocketTarget(getenv, home, os.Getppid())
		e.Socket = t
		if err != nil {
			return e, err
		}
	}
	return e, nil
}

// Run serves MCP on in/out and, once Claude Code is initialised, polls the
// hub. A configuration problem is logged and the server keeps answering
// MCP without polling, so `/mcp` shows it connected and the session works
// as before (the hook still delivers).
func Run(ctx context.Context, in io.Reader, out, errw io.Writer, env *Env, envErr error, version string) error {
	logf := func(f string, a ...any) { fmt.Fprintf(errw, f+"\n", a...) }
	srv := NewServer(in, out, version)
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if envErr == nil && env.Mode == ModeSocket {
		// Remove our reply socket here, synchronously: when Claude Code
		// closes stdin the process exits as soon as Run returns, before the
		// listener goroutine gets to clean up after itself.
		defer os.Remove(listenPath(env.Socket.Path)) //nolint:errcheck // best effort on exit
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		if envErr != nil {
			logf("iamhero-channel: not polling: %v", envErr)
			return
		}
		p := &Poller{BaseURL: env.BaseURL, Token: env.Token, SessionID: env.SessionID, SessionFile: env.SessionFile, HTTP: &http.Client{Timeout: 15 * time.Second}}
		push := srv.Push
		if env.Mode == ModeStdio {
			p.Gate = relayGate(env.RelayDir)
		}
		if env.Mode == ModeSocket {
			target := env.Socket
			target.From = startReplies(ctx, &target, p, logf)
			p.Gate = target.Check
			push = socketPush(target, logf)
		}
		logf("iamhero-channel: delivering via %s", env.Mode)
		p.Run(ctx, push, logf)
	}()
	return srv.Serve(ctx, ready)
}

// socketPush delivers through the socket and keeps the poller going when
// one write fails: unlike stdout, the socket can be briefly unavailable
// while Claude Code itself keeps running.
// The hub has already acked the message when we get it, so a failed write
// is retried a few times (Claude Code may be restarting its socket) before
// the message is given up and logged as lost.
func socketPush(t SocketTarget, logf func(string, ...any)) func(string) error {
	return func(text string) error {
		var err error
		for i, wait := range pushRetries {
			time.Sleep(wait)
			if err = t.Push(text); err == nil {
				return nil
			}
			logf("iamhero-channel: socket delivery attempt %d failed: %v", i+1, err)
		}
		logf("iamhero-channel: socket delivery failed, message lost: %v", err)
		return nil
	}
}

// pushRetries are the waits before each delivery attempt.
var pushRetries = []time.Duration{0, time.Second, 3 * time.Second}

// startReplies opens our own socket for the session's SendMessage answers
// and returns its address for `from`; "" when it could not be opened (the
// messages then say that replies do not arrive, delivery still works).
func startReplies(ctx context.Context, t *SocketTarget, p *Poller, logf func(string, ...any)) string {
	ready := make(chan struct{})
	failed := make(chan struct{})
	l := &ReplyListener{
		Path: listenPath(t.Path), Peer: t.Path, Logf: logf, Ready: ready,
		Post: postReply(p.HTTP, p.BaseURL, p.Token, p.current),
	}
	go func() {
		if err := l.Run(ctx); err != nil {
			logf("iamhero-channel: replies off: %v", err)
		}
		close(failed)
	}()
	// Name the socket only once our listener owns it: a file that merely
	// exists may be stale or someone else's.
	select {
	case <-ready:
		return "uds:" + l.Path
	case <-failed:
	case <-time.After(2 * time.Second):
		logf("iamhero-channel: replies off: socket not ready")
	}
	return ""
}
