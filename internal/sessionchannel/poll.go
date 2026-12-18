package sessionchannel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// sessionIDFormat is what a session id from the file may look like; the
// hook writes only ids of this form, anything else is ignored.
var sessionIDFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

// current is the session id to poll for: the file's, else the start one.
func (p *Poller) current() string {
	if p.SessionFile == "" {
		return p.SessionID
	}
	b, err := os.ReadFile(p.SessionFile)
	if err != nil {
		return p.SessionID
	}
	if sid := strings.TrimSpace(string(b)); sessionIDFormat.MatchString(sid) {
		return sid
	}
	return p.SessionID
}

// Poll intervals: every few seconds while the hub answers, slower after a
// failure so a hub outage does not turn into a request storm.
const (
	pollEvery    = 3 * time.Second
	pollBackoff  = 15 * time.Second
	requestLimit = 10 * time.Second
)

// Poller asks the hub for the session's pending messages with via=channel.
// The hub acks what it returns, so a message pushed here is never handed
// to the hook again.
type Poller struct {
	BaseURL   string // e.g. https://iamhero.dev
	Token     string // the hook token
	SessionID string // CLAUDE_CODE_SESSION_ID of the session that started us
	// SessionFile, when set, holds the claude process's current session id
	// (written by the hook on SessionStart/UserPromptSubmit). /clear and
	// resume change the id inside the same process; reading the file on
	// every poll lets the channel follow. Missing or bad file → SessionID.
	SessionFile string
	HTTP        *http.Client
	// Gate, when set, is asked before every poll; an error skips the poll
	// (logged once per change) so messages stay queued on the hub.
	Gate func() error
	// Every overrides pollEvery (tests).
	Every time.Duration
}

// pendingResponse mirrors agentmsg handlers.PendingResponse.
type pendingResponse struct {
	Count   int    `json:"count"`
	Context string `json:"context"`
}

// Run polls until ctx ends and pushes each non-empty answer. logf gets
// failures (stderr: Claude Code keeps it in its MCP log).
func (p *Poller) Run(ctx context.Context, push func(string) error, logf func(string, ...any)) {
	every := p.Every
	if every == 0 {
		every = pollEvery
	}
	wait := time.Duration(0)
	lastGate := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if p.Gate != nil {
			gerr := p.Gate()
			if msg := errText(gerr); msg != lastGate {
				if gerr != nil {
					logf("iamhero-channel: not polling: %v", gerr)
				}
				lastGate = msg
			}
			if gerr != nil {
				wait = pollBackoff
				continue
			}
		}
		text, err := p.fetch(ctx)
		if err != nil {
			logf("iamhero-channel: poll: %v", err)
			wait = pollBackoff
			continue
		}
		wait = every
		if text == "" {
			continue
		}
		if err := push(text); err != nil {
			// stdout is gone: Claude Code exited. Nothing more to do.
			logf("iamhero-channel: push: %v", err)
			return
		}
	}
}

func (p *Poller) fetch(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	q := url.Values{"session_id": {p.current()}, "via": {"channel"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.BaseURL+"/api/v1/agent-messages?"+q.Encode(), http.NoBody)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("get messages: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("get messages: status %d", resp.StatusCode)
	}
	var out pendingResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("decode messages: %w", err)
	}
	return out.Context, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
