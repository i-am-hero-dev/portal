package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"iamhero.dev/internal/runner/proto"
)

// Errors of hub calls the commands react to.
var (
	// ErrRevoked: the hub refused the runner token (revoked or unknown).
	ErrRevoked = errors.New("the hub refused this runner's token: it was revoked; pair again with `iamhero connect`")
	// ErrPairingGone: the code expired or was already collected.
	ErrPairingGone = errors.New("the pairing expired: run `iamhero connect` again")
)

// Client calls the hub. It is the only code on the machine that knows hub
// URLs (step 3 adds lease/heartbeat/report behind the Transport interface).
type Client struct {
	hub   string
	token string
	http  *http.Client
}

// NewClient creates a client for hub; token may be empty for pairing.
func NewClient(hub, token string) *Client {
	// The timeout is above the hub's 25 s lease long poll.
	return &Client{hub: strings.TrimRight(hub, "/"), token: token, http: &http.Client{Timeout: 40 * time.Second}}
}

// Pair asks the hub for a pairing code.
func (c *Client) Pair(ctx context.Context, name, host string) (*proto.PairResponse, error) {
	var out proto.PairResponse
	if err := c.post(ctx, proto.PathPair, proto.PairRequest{Name: name, Host: host}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Poll asks where the pairing stands.
func (c *Client) Poll(ctx context.Context, secret string) (*proto.PollResponse, error) {
	var out proto.PollResponse
	if err := c.post(ctx, proto.PathPairPoll, proto.PollRequest{Secret: secret}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Hello reports the runner's status.
func (c *Client) Hello(ctx context.Context, st *proto.Hello) (*proto.HelloResponse, error) {
	var out proto.HelloResponse
	if err := c.post(ctx, proto.PathHello, st, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hub+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("request %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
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
	case resp.StatusCode == http.StatusUnauthorized && c.token != "":
		return ErrRevoked
	case resp.StatusCode == http.StatusGone:
		return ErrPairingGone
	case resp.StatusCode == http.StatusNoContent:
		return errNoContent
	case resp.StatusCode >= 300:
		return &HubError{Path: path, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if err := json.Unmarshal(msg, out); err != nil {
		return fmt.Errorf("hub %s answered %d, not JSON (is %s an iamhero hub)", path, resp.StatusCode, c.hub)
	}
	return nil
}

// ErrRunGone: the hub no longer accepts reports for this run (it ended,
// e.g. failed by a deadline). The runner stops the work and cleans up.
var ErrRunGone = errors.New("the hub ended this run")

// Lease waits for the next run; nil when none came within the hub's wait.
func (c *Client) Lease(ctx context.Context) (*proto.Run, error) {
	var out proto.Run
	ok, err := c.postMaybe(ctx, proto.PathLease, struct{}{}, &out)
	if err != nil || !ok {
		return nil, err
	}
	return &out, nil
}

// Report sends a heartbeat or event of a run.
func (c *Client) Report(ctx context.Context, runID string, rep *proto.Report) (*proto.ReportReply, error) {
	var out proto.ReportReply
	err := c.post(ctx, fmt.Sprintf(proto.PathReportFmt, url.PathEscape(runID)), rep, &out)
	var he *HubError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil, ErrRunGone
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// postMaybe is post that treats 204 as "nothing" (ok=false).
func (c *Client) postMaybe(ctx context.Context, path string, body, out any) (bool, error) {
	err := c.post(ctx, path, body, out)
	if errors.Is(err, errNoContent) {
		return false, nil
	}
	return err == nil, err
}

var errNoContent = errors.New("no content")

// HubError is a non-2xx answer of the hub.
type HubError struct {
	Path    string
	Status  int
	Message string
}

// Error is the hub's own message when it sent one ({"error":{"message"}}),
// so a reason shown on a task reads as a sentence, not as JSON.
func (e *HubError) Error() string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(e.Message), &body) == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	return fmt.Sprintf("hub %s answered %d: %s", e.Path, e.Status, e.Message)
}

// PushToken asks the hub for a one-hour App token for one repo of a run.
func (c *Client) PushToken(ctx context.Context, runID, repo string) (string, error) {
	var out proto.PushToken
	if err := c.post(ctx, fmt.Sprintf(proto.PathPushTokenFmt, url.PathEscape(runID)), proto.RepoRequest{Repo: repo}, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

// PullToken asks the hub for a read-only App token for one repo of a run
// (mirror fetches, HERO-213). A hub without the endpoint (404) gets the
// push token as before, so a runner newer than its hub still fetches.
func (c *Client) PullToken(ctx context.Context, runID, repo string) (string, error) {
	var out proto.PushToken
	err := c.post(ctx, fmt.Sprintf(proto.PathPullTokenFmt, url.PathEscape(runID)), proto.RepoRequest{Repo: repo}, &out)
	var he *HubError
	if errors.As(err, &he) && he.Status == http.StatusNotFound && strings.Contains(he.Message, "Cannot POST") {
		return c.PushToken(ctx, runID, repo)
	}
	if err != nil {
		return "", err
	}
	return out.Token, nil
}

// OpenPR asks the hub to open the run's PR as the App.
func (c *Client) OpenPR(ctx context.Context, runID string, req *proto.OpenPRRequest) (*proto.Delivery, error) {
	var out proto.Delivery
	if err := c.post(ctx, fmt.Sprintf(proto.PathOpenPRFmt, url.PathEscape(runID)), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Deliver records how a repo's branch of a run was delivered.
func (c *Client) Deliver(ctx context.Context, runID string, d *proto.Delivery) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathDeliveryFmt, url.PathEscape(runID)), d, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// RepoAccess asks whether the App can deliver to repo.
func (c *Client) RepoAccess(ctx context.Context, repo string) (*proto.RepoAccess, error) {
	var out proto.RepoAccess
	if err := c.post(ctx, proto.PathRepoAccess, proto.RepoRequest{Repo: repo}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Handover asks the hub to move the run's task to review.
func (c *Client) Handover(ctx context.Context, runID string) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathHandoverFmt, url.PathEscape(runID)), struct{}{}, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// PostReview sends a check@v1 run's review to the hub, which stores it on
// the task (back moves a task in review to todo).
func (c *Client) PostReview(ctx context.Context, runID string, rv *proto.RunReview) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathReviewFmt, url.PathEscape(runID)), rv, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}
