// Package logincli is `iamhero login`: it gets this machine's hook token
// (the API token the Claude Code hook, the channel and the MCP connection
// use) by a code the owner confirms in the browser, and stores it in
// ~/.config/iamhero/hook-token. The token never reaches the terminal: it
// goes from the hub's answer straight into a 0600 file.
package logincli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"iamhero.dev/internal/hookpair/proto"
)

// DefaultHub is the hub `iamhero login` talks to without an argument.
const DefaultHub = "https://iamhero.dev"

// tokenFormat is what a hook token looks like; anything else the hub sends
// is refused so a broken answer never ends up in the file.
var tokenFormat = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Options configures one login.
type Options struct {
	// Hub is the hub URL (https, or http for localhost).
	Hub string
	// Host is this machine's hostname: it names the token "hook @ <host>".
	Host string
	// TokenPath is the file the token is written to.
	TokenPath string
	// Every overrides the poll interval the hub asks for (tests).
	Every time.Duration
	// RunnerName and SaveRunner ask for a runner too (the machine is not
	// one yet): the same approval then pairs it, and SaveRunner stores the
	// runner token. Empty/nil: only the hook token.
	RunnerName string
	SaveRunner func(hub, id, name, token string) error
}

// TokenPath returns ~/.config/iamhero/hook-token for home, the file the
// channel and the hook read.
func TokenPath(home string) string {
	return filepath.Join(home, ".config", "iamhero", "hook-token")
}

// CheckHubURL accepts https://host, or http only for localhost (dev hub).
func CheckHubURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("hub must be a URL like %s, got %q", DefaultHub, raw)
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", fmt.Errorf("hub must use https (http only for localhost), got %q", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// Login pairs this machine and writes the token file. It prints the code and
// the approval page, then waits until the owner decides or the code expires.
func Login(ctx context.Context, w io.Writer, o Options) error {
	hub, err := CheckHubURL(o.Hub)
	if err != nil {
		return err
	}
	host := strings.TrimSpace(o.Host)
	if host == "" {
		host = "unknown"
	}
	c := &client{hub: hub, http: &http.Client{Timeout: 30 * time.Second}}
	var st proto.StartResponse
	if err := c.post(ctx, proto.PathStart, proto.StartRequest{Name: "hook @ " + host, Host: host, RunnerName: runnerName(o)}, &st); err != nil {
		return err
	}
	fmt.Fprintf(w, "Logging in %s.\n\n    code  %s\n\nApprove it on %s\n(the code lasts %d minutes)\n", host, st.Code, st.URL, st.ExpiresIn/60)
	every := o.Every
	if every <= 0 {
		every = time.Duration(max(st.Interval, 1)) * time.Second
	}
	for {
		var got proto.PollResponse
		err := c.post(ctx, proto.PathPoll, proto.PollRequest{Secret: st.Secret}, &got)
		switch {
		case errors.Is(err, errGone):
			return errors.New("the code expired: run `iamhero login` again")
		case err != nil:
			// A network blip: keep waiting, the code's expiry ends it.
		case got.State == proto.StateDenied:
			return errors.New("the login was denied on the hub")
		case got.State == proto.StateApproved:
			if err := writeToken(o.TokenPath, got.Token); err != nil {
				return err
			}
			fmt.Fprintf(w, "\nLogged in. Token saved to %s (not shown).\n", o.TokenPath)
			return saveRunner(w, hub, o, &got)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

// writeToken stores the token with 0600 in a 0700 directory. It writes a
// temp file in the same directory and renames it, so a reader (the channel)
// never sees half a token and an old file's looser mode is not kept.
func writeToken(path, token string) error {
	if !tokenFormat.MatchString(token) {
		return errors.New("the hub sent no usable token")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	f, err := os.CreateTemp(dir, ".hook-token-*")
	if err != nil {
		return fmt.Errorf("write token: %w", err)
	}
	tmp := f.Name()
	_, werr := f.WriteString(token + "\n")
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, 0o600)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write token: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write token: %w", err)
	}
	return nil
}

var errGone = errors.New("login expired")

type client struct {
	hub  string
	http *http.Client
}

func (c *client) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hub+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("request %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call hub %s: %w", path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	msg, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read hub answer %s: %w", path, err)
	}
	switch {
	case resp.StatusCode == http.StatusGone:
		return errGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("hub %s answered %d: %s", path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.Unmarshal(msg, out); err != nil {
		return fmt.Errorf("hub %s answered %d, not JSON (is %s an iamhero hub)", path, resp.StatusCode, c.hub)
	}
	return nil
}

func runnerName(o Options) string {
	if o.SaveRunner == nil {
		return ""
	}
	return o.RunnerName
}

// saveRunner stores the runner the hub created with the login, or says
// why there is none. The hook token is already saved either way.
func saveRunner(w io.Writer, hub string, o Options, got *proto.PollResponse) error {
	switch {
	case o.SaveRunner == nil:
		return nil
	case got.RunnerToken != "":
		if !tokenFormat.MatchString(got.RunnerToken) {
			return errors.New("the hub sent no usable runner token")
		}
		return o.SaveRunner(hub, got.RunnerID, got.RunnerName, got.RunnerToken)
	case got.RunnerError != "":
		fmt.Fprintf(w, "Not paired as a runner: %s\n", got.RunnerError)
	}
	return nil
}
