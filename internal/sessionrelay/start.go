package sessionrelay

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"iamhero.dev/internal/sessionchannel"
)

// New builds the relay for this machine: hub is the runner's hub URL, the
// token is the hook token (~/.config/iamhero/hook-token, written by
// `iamhero login`), the sessions are those under ~/.claude/sessions. An
// error means the relay cannot run (no hook token yet); the runner still
// works without it.
func New(hub string, logf func(string, ...any)) (*Relay, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("home dir: %w", err)
	}
	tok, err := HookToken(home)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname() //nolint:errcheck // a missing hostname only shortens the runner id
	return &Relay{
		Hub:        &Hub{BaseURL: strings.TrimRight(hub, "/"), Token: tok, HTTP: &http.Client{}, Machine: shortHost(host)},
		Codex:      NewCodexLink(home),
		Pi:         &PiLink{Dir: PiDir(home)},
		Dir:        filepath.Join(home, ".claude", "sessions"),
		OutboxPath: OutboxPath(home),
		StatePath:  StatePath(home),
		RunnerID:   runnerID(host, os.Getpid()),
		Logf:       logf,
	}, nil
}

// runnerID is host-pid with only the characters the hub accepts.
func runnerID(host string, pid int) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, host)
	id := clean + "-" + strconv.Itoa(pid)
	if len(id) > 64 {
		id = id[len(id)-64:]
	}
	return id
}

// shortHost is the machine label the Claude hook sends too (X-Machine):
// the hostname up to the first dot.
func shortHost(host string) string {
	if host == "" {
		return "unknown"
	}
	h := strings.SplitN(host, ".", 2)[0]
	if r := []rune(h); len(r) > 64 {
		h = string(r[:64])
	}
	return h
}

// HookToken reads the machine's hook token, which the relay uses for the
// hub; an error says how to get one.
func HookToken(home string) (string, error) {
	b, err := os.ReadFile(filepath.Join(home, ".config", "iamhero", "hook-token")) //nolint:gosec // our own config file
	if err != nil {
		return "", fmt.Errorf("no hook token (run iamhero login): %w", err)
	}
	tok := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
	if !sessionchannel.ValidToken(tok) {
		return "", fmt.Errorf("hook token file does not hold a token (run iamhero login)")
	}
	return tok, nil
}
