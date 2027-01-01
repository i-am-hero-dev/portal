package runnercli

import (
	"bytes"
	"context"

	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// LogSender posts output of a run to the hub. The Client implements it; a
// Transport that does not (a test fake) simply gets no log.
type LogSender interface {
	// SendLog posts text; replace sets the hub's whole tail instead of
	// appending. ErrRunGone when the hub no longer takes output for the run.
	SendLog(ctx context.Context, runID, text string, replace bool) error
}

// SendLog posts a chunk of a run's output as text/plain.
func (c *Client) SendLog(ctx context.Context, runID, text string, replace bool) error {
	path := fmt.Sprintf(proto.PathLogFmt, url.PathEscape(runID))
	ctx, sent, err := c.pause.admit(ctx, path, false)
	if err != nil {
		return err
	}
	defer sent()
	u := c.hub + path
	if replace {
		u += "?replace=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader([]byte(text)))
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	setLeaseHeader(req)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call hub: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if staleResponse(resp) {
		return ErrStaleEpoch
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096)) //nolint:errcheck // best effort message
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrRunGone
	case resp.StatusCode >= 300:
		return &HubError{Path: proto.PathLogFmt, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg)), RetryAfter: resp.Header.Get("Retry-After")}
	}
	return nil
}

// Limits of the shipper. chunkBytes stays under the hub's cap
// (proto.MaxLogChunk) with room for the cut at a line end.
const (
	chunkBytes     = proto.MaxLogChunk - 2<<10
	maxPartialLine = 8 << 10   // a line longer than this is sent without waiting for its newline
	maxPending     = 256 << 10 // unsent output kept; the hub keeps 32 K characters anyway
	shipEvery      = 2 * time.Second
)

// LogShipper sends a run's output to the hub in the background.
// Output comes in through Write (a stream, appended) or Snapshot (a terminal
// screen, replacing); a goroutine masks it and posts it every couple of
// seconds, whole lines only, so a secret is never cut in two by a chunk
// boundary. It is best effort: a failed post drops that chunk (retrying
// would repeat lines and hold memory), except one refused for the rate limit,
// which stays pending. A run the hub no longer accepts output for stops the
// shipping. The log never touches the run's own state.
type LogShipper struct {
	Send  LogSender
	RunID string
	Mask  *Masker
	Log   *zap.Logger
	// Every is the time between posts (0 = 2 s).
	Every time.Duration

	mu        sync.Mutex
	pending   string // unsent stream output
	refused   string // masked output that a rate limit refused; only flush uses it
	snap      string // newest unsent snapshot
	snapDirty bool
	lastSnap  string // what the hub has as a snapshot
	gone      bool
}

// Write adds stream output.
func (s *LogShipper) Write(text string) {
	if s == nil || text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = bounded(s.pending + text)
}

// bounded keeps the end of a pending output that grew too long.
func bounded(pending string) string {
	if len(pending) <= maxPending {
		return pending
	}
	return strings.ToValidUTF8(pending[len(pending)-maxPending/2:], "")
}

// Snapshot sets the newest screen; only the newest one is sent.
func (s *LogShipper) Snapshot(text string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.snap, s.snapDirty = text, true
	s.mu.Unlock()
}

// flush masks and sends what is pending. final also sends a last partial line. The error is
// a rate limit: what it refused is pending again.
func (s *LogShipper) flush(ctx context.Context, final bool) error {
	s.mu.Lock()
	text, snap, dirty, gone := s.pending, s.snap, s.snapDirty, s.gone
	cut := len(text)
	if !final {
		cut = strings.LastIndex(text, "\n") + 1
		if cut == 0 && len(text) > maxPartialLine {
			cut = len(text)
		}
	}
	s.pending, s.snapDirty = text[cut:], false
	s.mu.Unlock()
	if gone {
		return nil
	}
	// What was refused is masked already: the masker keeps state and reads each text once.
	out := s.refused
	if cut > 0 {
		out = bounded(out + s.Mask.Text(text[:cut]))
	}
	s.refused = ""
	pieces := splitChunks(out, chunkBytes)
	for i, piece := range pieces {
		if more, err := s.post(ctx, piece, false); err != nil {
			s.refused = strings.Join(pieces[i:], "")
			s.keepSnapshot(dirty)
			return err
		} else if !more {
			return nil
		}
	}
	if dirty {
		masked := tailBytes(s.Mask.Fresh().Text(snap), chunkBytes)
		if masked != s.lastSnap {
			more, err := s.post(ctx, masked, true)
			if err != nil {
				s.keepSnapshot(true)
				return err
			}
			if more {
				s.lastSnap = masked
			}
		}
	}
	return nil
}

// splitChunks cuts text into pieces of at most max bytes, at a newline when
// there is one in the piece, never inside a UTF-8 character.
func splitChunks(text string, max int) []string {
	var out []string
	for len(text) > max {
		n := strings.LastIndex(text[:max], "\n") + 1
		if n == 0 {
			n = max
			for n > 0 && !isRuneStart(text[n]) {
				n--
			}
		}
		out = append(out, text[:n])
		text = text[n:]
	}
	if text != "" {
		out = append(out, text)
	}
	return out
}

// isRuneStart reports whether b begins a UTF-8 character.
func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// tailBytes keeps the last max bytes of text, starting at a line start when
// it can.
func tailBytes(text string, max int) string {
	if len(text) <= max {
		return text
	}
	t := text[len(text)-max:]
	if i := strings.Index(t, "\n"); i >= 0 && i < len(t)-1 {
		return t[i+1:]
	}
	return strings.ToValidUTF8(t, "")
}

// startLog starts shipping the output of the run r when the hub takes it
// (a Transport that is a LogSender; test runs print nothing). The masker
// knows the credentials of this run: the MCP token and endpoint key the hub
// handed out, every run secret (whatever its name), and the secret-named
// variables of the agent's environment. It returns nil and a no-op stop when
// nothing is shipped; stop is safe to call twice.
func (l *Loop) startLog(ctx context.Context, r *proto.Run, ep HostEndpoint, secrets map[string]string, log *zap.Logger) (*LogShipper, func()) {
	sender, ok := l.Hub.(LogSender)
	if !ok || r.Mode == model.ModeTest {
		return nil, func() {}
	}
	extra := []string{r.MCPToken, ep.Key}
	for _, v := range secrets {
		extra = append(extra, v)
	}
	s := &LogShipper{Send: sender, RunID: r.ID, Mask: NewMasker(maskValues(agentEnv(l.configDir(r.ID)), extra...)...), Log: log}
	return s, s.Start(ctx)
}
