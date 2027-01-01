package runnercli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// shotAttacher sends a browser-check screenshot to the hub.
type shotAttacher interface {
	AttachShot(ctx context.Context, runID, name string, data []byte) error
}

var _ shotAttacher = (*Client)(nil)

// AttachShot posts one screenshot (raw PNG) to the hub.
func (c *Client) AttachShot(ctx context.Context, runID, name string, data []byte) error {
	if c.directUploads.Load() {
		return c.attachDirect(ctx, fmt.Sprintf(proto.PathShotFmt, url.PathEscape(runID)), name, data)
	}
	path := fmt.Sprintf(proto.PathShotFmt, url.PathEscape(runID))
	ctx, sent, err := c.pause.admit(ctx, path, false)
	if err != nil {
		return err
	}
	defer sent()
	u := c.hub + path + "?name=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "image/png")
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
	if resp.StatusCode >= 300 {
		return &HubError{Path: proto.PathShotFmt, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg)), RetryAfter: resp.Header.Get("Retry-After")}
	}
	return nil
}

// maxShotBytes: the attachment service takes up to 5 MB a file; a full-page
// screenshot of a very long page can be bigger and is skipped.
const maxShotBytes = 5 << 20

// sendShots attaches the screenshots of the run's last verify, at most
// MaxRunShots. A screenshot that cannot be sent is logged, never fatal:
// the check's result is already in the run.
func (a *autoRun) sendShots(ctx context.Context, shots []string) {
	hub, ok := a.l.Hub.(shotAttacher)
	if !ok || len(shots) == 0 {
		return
	}
	if len(shots) > proto.MaxRunShots {
		shots = shots[:proto.MaxRunShots]
	}
	for _, s := range shots {
		data, err := os.ReadFile(s) //nolint:gosec // G304: the runner's own screenshot folder
		if err != nil || len(data) > maxShotBytes {
			a.log.Warn("screenshot not sent", zap.String("file", s), zap.Int("bytes", len(data)), zap.Error(err))
			continue
		}
		if err := hub.AttachShot(ctx, a.r.ID, filepath.Base(s), data); err != nil {
			a.log.Warn("screenshot not sent", zap.String("file", s), zap.Error(err))
		}
	}
}
