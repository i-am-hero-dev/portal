package push

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Client is the source machine's side of the wire. It only makes outbound
// HTTPS requests; the machine opens no port and serves nothing.
type Client struct {
	BaseURL string // https://files.example.com
	Token   string // push token from Enroll
	HTTP    *http.Client
}

// ClientState is what the source machine keeps after pairing: where to push
// and the token. The file holds a secret, so it is written with mode 0600.
type ClientState struct {
	To     string `json:"to"`
	Token  string `json:"token"`
	Target string `json:"target"`
}

// checkBase accepts an https URL, or http only for a loopback host (tests and
// local trials): a push token must never cross the network in clear text.
func checkBase(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("push address %q is not a URL", base)
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme == "https" || (u.Scheme == "http" && local) {
		return u, nil
	}
	return nil, errors.New("push address must be https:// (http only for localhost)")
}

func httpClient(hc *http.Client) *http.Client {
	if hc != nil {
		return hc
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

// Enroll trades a pairing code for a token. The caller saves the result.
func Enroll(ctx context.Context, base, code string, hc *http.Client) (*ClientState, error) {
	u, err := checkBase(base)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return nil, fmt.Errorf("encode code: %w", err)
	}
	c := &Client{BaseURL: u.String(), HTTP: httpClient(hc)}
	var out EnrollReply
	if err = c.call(ctx, http.MethodPost, "/push/enroll", body, nil, &out); err != nil {
		return nil, fmt.Errorf("pairing: %w", err)
	}
	return &ClientState{To: u.String(), Token: out.Token, Target: out.Target}, nil
}

// Manifest sends the full local list and returns what the host wants.
func (c *Client) Manifest(ctx context.Context, m Manifest) (Plan, error) {
	req := ManifestRequest{Files: make([]Entry, 0, len(m))}
	for _, e := range m {
		req.Files = append(req.Files, e)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Plan{}, fmt.Errorf("encode manifest: %w", err)
	}
	var pl Plan
	if err = c.call(ctx, http.MethodPost, "/push/manifest", body, nil, &pl); err != nil {
		return Plan{}, fmt.Errorf("manifest: %w", err)
	}
	return pl, nil
}

// Put uploads one file's bytes under its relative path, with their hash.
func (c *Client) Put(ctx context.Context, rel string, data []byte) error {
	sum := sha256.Sum256(data)
	hdr := map[string]string{"X-Content-SHA256": hex.EncodeToString(sum[:])}
	if err := c.call(ctx, http.MethodPut, "/push/file/"+escapePath(rel), data, hdr, nil); err != nil {
		return fmt.Errorf("upload %s: %w", rel, err)
	}
	return nil
}

// Delete asks the host to move a file to its trash.
func (c *Client) Delete(ctx context.Context, rel string) error {
	if err := c.call(ctx, http.MethodDelete, "/push/file/"+escapePath(rel), nil, nil, nil); err != nil {
		return fmt.Errorf("delete %s: %w", rel, err)
	}
	return nil
}

// escapePath escapes each segment, keeping the slashes.
func escapePath(rel string) string {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// call makes one request. A non-2xx answer becomes an error carrying the
// host's one-line reason; a 2xx body is decoded into out when out is set.
func (c *Client) call(ctx context.Context, method, p string, body []byte, hdr map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+p, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if c.Token != "" {
		req.Header.Set("X-Push-Token", c.Token)
	}
	if body != nil && method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := httpClient(c.HTTP).Do(req)
	if err != nil {
		return fmt.Errorf("send: %w: %w", ErrUnreachable, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512)) //nolint:errcheck // only the start of an error text is wanted
		return &StatusError{Code: res.StatusCode, Msg: strings.TrimSpace(string(msg))}
	}
	if out == nil {
		return nil
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, maxManifestBytes)).Decode(out); err != nil {
		return fmt.Errorf("decode answer: %w", err)
	}
	return nil
}

// ErrUnreachable marks a request that got no answer at all (no network, DNS,
// timeout): the same will happen for every other file, so a pass stops.
var ErrUnreachable = errors.New("host is unreachable")

// StatusError is a refusal from the host. The code tells the caller whether
// trying again can help: 5xx and 429 may, 4xx otherwise will not.
type StatusError struct {
	Code int
	Msg  string
}

func (e *StatusError) Error() string { return fmt.Sprintf("host answered %d: %s", e.Code, e.Msg) }

// Retryable reports whether the same request may succeed later.
func (e *StatusError) Retryable() bool { return e.Code >= 500 || e.Code == http.StatusTooManyRequests }

// SaveState writes the client state atomically with mode 0600.
func SaveState(path string, st *ClientState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode push state: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("push state dir: %w", err)
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write push state: %w", err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace push state: %w", err)
	}
	return nil
}

// LoadState reads the state a pairing saved.
func LoadState(path string) (*ClientState, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the operator's own state path
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no push state at %s: run files-proxy push enroll <code> --to URL first", path)
	}
	if err != nil {
		return nil, fmt.Errorf("read push state: %w", err)
	}
	var st ClientState
	if err = json.Unmarshal(raw, &st); err != nil || st.To == "" || st.Token == "" {
		return nil, fmt.Errorf("push state %s is broken: pair again", path)
	}
	return &st, nil
}
