package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/tggo/claude-agent-go/transport"
)

// inputTransport runs claude through inner but keeps its stdin open. The
// runner library gives claude the prompt as a reader that ends (EOF), which
// leaves no way to add a message later; this turns the prompt into the first
// stream-json user message and hands the open stdin to the liveInput.
// It is a transport wrapper because the library offers no stdin option.
type inputTransport struct {
	inner transport.Transport
	live  *liveInput
}

var (
	_ transport.Transport  = (*inputTransport)(nil)
	_ transport.Starter    = (*inputTransport)(nil)
	_ transport.Terminator = (*inputTransport)(nil)
)

// Command delegates; the library calls Start below.
func (t *inputTransport) Command(ctx context.Context, args []string, opt transport.CommandOpts) *exec.Cmd {
	return t.inner.Command(ctx, args, opt)
}

// Terminate delegates to the inner transport when it can stop a remote run
// (the Apple sandbox stops its container this way); otherwise there is
// nothing to do beyond the process kill the library does itself.
func (t *inputTransport) Terminate(ctx context.Context, id string) error {
	if term, ok := t.inner.(transport.Terminator); ok {
		return term.Terminate(ctx, id)
	}
	return nil
}

// streamInputArgs adds what stream-json input needs: --print (the input
// format only works with it) and --input-format stream-json.
func streamInputArgs(args []string) []string {
	out := slices.Clone(args)
	if !slices.Contains(out, "--print") && !slices.Contains(out, "-p") {
		out = append(out, "--print")
	}
	return append(out, "--input-format", "stream-json")
}

// Start launches claude with an open stdin pipe (a nil Stdin asks the
// transport for one), writes the prompt as the first user message and gives
// the pipe to the liveInput. A pipe, not a reader: exec waits for a reader
// to end, which would hang the process exit on a reader nobody closes.
func (t *inputTransport) Start(ctx context.Context, args []string, opt transport.CommandOpts, stdio transport.Stdio) (transport.Process, error) {
	var prompt []byte
	if stdio.Stdin != nil {
		var err error
		if prompt, err = io.ReadAll(stdio.Stdin); err != nil {
			return nil, fmt.Errorf("read prompt: %w", err)
		}
	}
	stdio.Stdin = nil
	p, err := transport.Start(ctx, t.inner, streamInputArgs(args), opt, stdio)
	if err != nil {
		return nil, err
	}
	w := p.Stdin()
	if w == nil {
		stopNow(p)
		return nil, fmt.Errorf("transport gave no stdin pipe")
	}
	line, err := userMessageLine(string(prompt))
	if err == nil {
		_, err = w.Write(line)
	}
	if err != nil {
		stopNow(p)
		return nil, fmt.Errorf("write first prompt: %w", err)
	}
	t.live.attach(w)
	return p, nil
}

// stopNow ends a process that was started but cannot be used, and reaps it.
func stopNow(p transport.Process) {
	p.Stop(time.Second, make(chan struct{}))
	go func() { _ = p.Wait() }() //nolint:errcheck // reaping only; the start already failed
}

// hubMessages reads the owner's messages for a session from the hub's
// agent-messages endpoint (the one the channel plugin polls), as the run.
type hubMessages struct {
	BaseURL string
	Token   string // the run's own task-scoped token
	HTTP    *http.Client
}

// pendingMessages mirrors the endpoint's JSON answer.
type pendingMessages struct {
	Count   int    `json:"count"`
	Context string `json:"context"`
}

// fetchLimit bounds one poll so a stuck hub cannot hold the final drain.
const fetchLimit = 10 * time.Second

// Fetch implements messageSource. via=channel is the delivery path whose
// polling /sessions shows as "push".
func (h *hubMessages) Fetch(ctx context.Context, sessionID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchLimit)
	defer cancel()
	q := url.Values{"session_id": {sessionID}, "via": {"channel"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(h.BaseURL, "/")+"/api/v1/agent-messages?"+q.Encode(), http.NoBody)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	resp, err := h.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("get messages: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("get messages: status %d", resp.StatusCode)
	}
	var out pendingMessages
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("decode messages: %w", err)
	}
	return out.Context, nil
}
