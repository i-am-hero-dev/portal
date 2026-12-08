package vaultfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Use is one link use, reported to the hub for the audit log. It never
// carries the token or the session string.
type Use struct {
	JTI    string    `json:"jti"`
	Path   string    `json:"path"`
	Task   string    `json:"task"`
	User   string    `json:"user"`
	IP     string    `json:"ip"`
	UA     string    `json:"ua"`
	Status int       `json:"status"`
	At     time.Time `json:"at"`
}

// maxQueued bounds uses kept while the hub is unreachable.
const maxQueued = 2000

type usageQueue struct {
	mu      sync.Mutex
	uses    []Use
	dropped int // uses dropped because the queue was full, since last read
}

func (q *usageQueue) add(u *Use) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.uses) < maxQueued {
		q.uses = append(q.uses, *u)
		return
	}
	q.dropped++
}

// droppedSince returns and resets the dropped count (logged by the beat).
func (q *usageQueue) droppedSince() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.dropped
	q.dropped = 0
	return n
}

// take removes up to n uses; put them back with requeue on failure.
func (q *usageQueue) take(n int) []Use {
	q.mu.Lock()
	defer q.mu.Unlock()
	n = min(n, len(q.uses))
	out := append([]Use(nil), q.uses[:n]...)
	q.uses = q.uses[n:]
	return out
}

func (q *usageQueue) requeue(u []Use) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.uses = append(u, q.uses...)
	if len(q.uses) > maxQueued {
		q.dropped += len(q.uses) - maxQueued
		q.uses = q.uses[:maxQueued]
	}
}

// hubClient calls the hub's vault API (outbound only).
type hubClient struct {
	base  string
	token string
	http  *http.Client
}

func newHubClient(base, token string) *hubClient {
	return &hubClient{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: 15 * time.Second}}
}

func (c *hubClient) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("request %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("X-Vault-Token", c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call hub %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) //nolint:errcheck // a short read only shortens the error text
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub %s: %s: %s", path, resp.Status, strings.TrimSpace(string(raw)))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

type enrolled struct {
	VaultID string `json:"vault_id"`
	Name    string `json:"name"`
	Token   string `json:"token"`
}

// Enroll spends a one-time code from the hub and writes the state file.
// Enrolling again (moved machine) keeps the session key.
func Enroll(ctx context.Context, hubURL, code, statePath string) (*State, error) {
	if err := checkHubURL(hubURL); err != nil {
		return nil, err
	}
	var out enrolled
	if err := newHubClient(hubURL, "").post(ctx, "/api/vaults/enroll", map[string]string{"code": code}, &out); err != nil {
		return nil, err
	}
	st := &State{HubURL: hubURL, VaultID: out.VaultID, Name: out.Name, Token: out.Token}
	if old, err := LoadState(statePath); err == nil {
		st.SessionKey = old.SessionKey
	}
	if err := st.Save(statePath); err != nil {
		return nil, err
	}
	return st, nil
}

type beatIn struct {
	BaseURL   string    `json:"base_url"`
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
	Healthy   bool      `json:"healthy"`
	Files     int       `json:"files"`
}

type beatOut struct {
	VaultID string            `json:"vault_id"`
	Keys    map[string]string `json:"keys"`
}
