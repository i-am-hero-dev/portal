package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Herdr drives the owner's herdr: herdr-app opens a space in the window the
// owner looks at, hc (herdr-core) reports on and ends the terminal in it.
// The older `herdr` multiplexer is not used (the owner works in
// herdr-core; HERO-224 prod check).
type Herdr struct {
	// Run executes args[0] (herdr-app or hc) with the rest; tests replace it.
	Run func(ctx context.Context, args ...string) ([]byte, error)
}

// herdrBins are the only programs Herdr runs.
var herdrBins = map[string]bool{"herdr-app": true, "hc": true}

// call runs one command and decodes its JSON reply into out. Both tools
// answer errors as JSON: herdr-app {"error":"text"}, hc {"error":{"kind",
// "message"}}.
func (h *Herdr) call(ctx context.Context, out any, args ...string) error {
	if !herdrBins[args[0]] {
		return fmt.Errorf("herdr: %q is not a herdr program", args[0])
	}
	run := h.Run
	if run == nil {
		run = func(ctx context.Context, args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, args[0], args[1:]...).Output() //nolint:gosec // fixed binaries, checked arguments
		}
	}
	raw, err := run(ctx, args...)
	var reply struct {
		Error json.RawMessage `json:"error"`
	}
	if jerr := json.Unmarshal(raw, &reply); jerr != nil {
		if err != nil {
			return fmt.Errorf("%s %s: %w: %s", args[0], args[1], err, strings.TrimSpace(string(raw)))
		}
		return fmt.Errorf("%s %s: not JSON: %s", args[0], args[1], strings.TrimSpace(string(raw)))
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		return herdrError(args[0], reply.Error)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", args[0], args[1], err)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func herdrError(bin string, raw json.RawMessage) error {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return &HerdrError{Bin: bin, Message: text}
	}
	var obj struct{ Kind, Message string }
	if err := json.Unmarshal(raw, &obj); err != nil {
		return &HerdrError{Bin: bin, Message: string(raw)}
	}
	return &HerdrError{Bin: bin, Kind: obj.Kind, Message: obj.Message}
}

// HerdrError is an error reply of herdr-app or hc.
type HerdrError struct{ Bin, Kind, Message string }

func (e *HerdrError) Error() string {
	if e.Kind != "" {
		return e.Bin + ": " + e.Kind + ": " + e.Message
	}
	return e.Bin + ": " + e.Message
}

// isKind reports whether err is an hc error of that kind (e.g. not_found).
func isKind(err error, kind string) bool {
	var he *HerdrError
	return errors.As(err, &he) && he.Kind == kind
}

// hcTerminal is what `hc get --json` says about a terminal.
type hcTerminal struct {
	State  string `json:"state"` // live, finished
	Status *struct {
		App   string `json:"app"`   // claude-code while claude runs
		State string `json:"state"` // working, blocked, done (its turn), error
	} `json:"status"`
	Foreground *struct {
		Argv []string `json:"argv"`
	} `json:"foreground"`
}

// claudeRuns: claude is the terminal's program right now. herdr-app starts
// it under a login shell that stays after claude exits, so "live" alone
// does not mean the agent is still there.
func (t *hcTerminal) claudeRuns() bool {
	if t.Status != nil && t.Status.App == "claude-code" {
		return true
	}
	return t.Foreground != nil && len(t.Foreground.Argv) > 0 && strings.HasSuffix(t.Foreground.Argv[0], "claude")
}

// blocked: claude waits for the owner (a question or an approval).
func (t *hcTerminal) blocked() bool { return t.Status != nil && t.Status.State == "blocked" }
