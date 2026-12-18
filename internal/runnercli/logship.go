package runnercli

import (
	"bytes"
	"context"
	"errors"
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

// SendLog posts a chunk of a run's output as text/plain (HERO-167).
func (c *Client) SendLog(ctx context.Context, runID, text string, replace bool) error {
	u := c.hub + fmt.Sprintf(proto.PathLogFmt, url.PathEscape(runID))
	if replace {
		u += "?replace=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader([]byte(text)))
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call hub: %w", err)
	}
	defer resp.Body.Close()                               //nolint:errcheck // read-only body
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096)) //nolint:errcheck // best effort message
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrRunGone
	case resp.StatusCode >= 300:
		return &HubError{Path: proto.PathLogFmt, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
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

// LogShipper sends a run's output to the hub in the background (HERO-167).
// Output comes in through Write (a stream, appended) or Snapshot (a terminal
// screen, replacing); a goroutine masks it and posts it every couple of
// seconds, whole lines only, so a secret is never cut in two by a chunk
// boundary. It is best effort: a failed post drops that chunk (retrying
// would repeat lines and hold memory), and a run the hub no longer accepts
// output for stops the shipping. The log never touches the run's own state.
type LogShipper struct {
	Send  LogSender
	RunID string
	Mask  *Masker
	Log   *zap.Logger
	// Every is the time between posts (0 = 2 s).
	Every time.Duration

	mu        sync.Mutex
	pending   string // unsent stream output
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
	s.pending += text
	if len(s.pending) > maxPending {
		s.pending = strings.ToValidUTF8(s.pending[len(s.pending)-maxPending/2:], "")
	}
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

// Start ships in the background until stop is called; stop sends what is
// left (also after ctx ended: the last lines of a stopped run are the
// interesting ones) and waits for it.
func (s *LogShipper) Start(ctx context.Context) (stop func()) {
	every := s.Every
	if every == 0 {
		every = shipEvery
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				s.flush(ctx, false)
			case <-quit:
				fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				s.flush(fctx, true)
				return
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(quit) }); <-done }
}

// flush masks and sends what is pending. final also sends a last partial line.
func (s *LogShipper) flush(ctx context.Context, final bool) {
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
		return
	}
	if cut > 0 {
		for _, piece := range splitChunks(s.Mask.Text(text[:cut]), chunkBytes) {
			if !s.post(ctx, piece, false) {
				return
			}
		}
	}
	if dirty {
		masked := tailBytes(s.Mask.Fresh().Text(snap), chunkBytes)
		if masked != s.lastSnap && s.post(ctx, masked, true) {
			s.lastSnap = masked
		}
	}
}

// post sends one chunk; false means stop (the hub ended the run).
func (s *LogShipper) post(ctx context.Context, text string, replace bool) bool {
	err := s.Send.SendLog(ctx, s.RunID, text, replace)
	switch {
	case err == nil:
	case errors.Is(err, ErrRunGone):
		s.mu.Lock()
		s.gone = true
		s.mu.Unlock()
		return false
	default:
		// Dropped, not retried: a retry could repeat lines. Debug only: a hub
		// that is briefly away is not news, the run itself reports it.
		s.Log.Debug("send run log", zap.Error(err))
	}
	return true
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
