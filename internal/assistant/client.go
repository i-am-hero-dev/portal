// Package assistant — client.go talks to the runner container.
package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"iamhero.dev/internal/assistant/protocol"
)

// Runner is the client of cmd/assistant-runner.
type Runner struct {
	url, secret string
	http        *http.Client
}

// NewRunner creates a client for the runner at url (http://127.0.0.1:8095).
func NewRunner(url, secret string) *Runner {
	// No client timeout: a turn may take minutes; the request context
	// (the browser's stream) bounds it.
	return &Runner{url: url, secret: secret, http: &http.Client{Timeout: 0}}
}

// Run sends one turn and calls emit for every event until done/error.
func (r *Runner) Run(ctx context.Context, req *protocol.RunRequest, emit func(protocol.Event)) error {
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode turn: %w", err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url+"/run", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build turn request: %w", err)
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+r.secret)
	resp, err := r.http.Do(hreq)
	if err != nil {
		return fmt.Errorf("reach the assistant runner: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // read-only response body
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("assistant runner answered %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var ev protocol.Event
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type != "" {
			emit(ev)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read turn stream: %w", err)
	}
	return nil
}

// Healthy reports whether the runner answers /healthz.
func (r *Runner) Healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close() //nolint:errcheck // status is all we need
	return resp.StatusCode == http.StatusNoContent
}
