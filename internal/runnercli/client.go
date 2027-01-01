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
	"sync"
	"sync/atomic"
	"time"

	"iamhero.dev/internal/runner/model"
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
	hub           string
	token         string
	http          *http.Client
	directUploads atomic.Bool
	uploadPoll    time.Duration // 0 = 1 s, see SetUploadPoll
	reports       reportOrder
	numbered      atomic.Bool    // the hub knows the numbers of reports
	threadServers sync.Map       // run id → its MCP servers while its Codex thread is started
	later         sync.WaitGroup // the lost agents that wait for the hub to take them
	pause         *hubPause      // the times the hub named after a rate limit
}

// NewClient creates a client for hub; token may be empty for pairing.
func NewClient(hub, token string) *Client {
	// The timeout is above the hub's 25 s lease long poll.
	pause := newHubPause()
	return &Client{hub: strings.TrimRight(hub, "/"), token: token, pause: pause,
		http: &http.Client{Timeout: 40 * time.Second, Transport: pause}}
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

// Hello reports the runner's status. The doctor lines are folded here, after the last one
// was added, into what the hub stores.
func (c *Client) Hello(ctx context.Context, st *proto.Hello) (*proto.HelloResponse, error) {
	var out proto.HelloResponse
	sent := *st
	sent.Doctor = model.FoldDoctor(st.Doctor, model.MaxDoctorLines)
	if err := c.post(ctx, proto.PathHello, &sent, &out); err != nil {
		return nil, err
	}
	c.directUploads.Store(out.DirectUploads)
	return &out, nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	return c.postWithOperation(ctx, path, body, out, "", false)
}

func (c *Client) postWithOperation(ctx context.Context, path string, body, out any, op string, poll bool) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	ctx, sent, err := c.pause.admit(ctx, path, isPoll(path, body))
	if err != nil {
		return err
	}
	defer sent()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hub+path, bytes.NewReader(raw)) //nolint:gosec // the hub of the runner's own config
	if err != nil {
		return fmt.Errorf("request %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	setLeaseHeader(req)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if op != "" {
		req.Header.Set(proto.GitOperationHeader, op)
		if poll {
			req.Header.Set(proto.GitPendingHeader, "1")
		}
	}
	resp, err := c.http.Do(req) //nolint:gosec // as above
	if err != nil {
		return fmt.Errorf("call hub %s: %w", path, err)
	}
	received := c.pause.now()
	defer resp.Body.Close() //nolint:errcheck // read-only body
	msg, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	// A refusal is told by its status and header, so a body that is cut does not lose it.
	if err != nil && resp.StatusCode != http.StatusTooManyRequests {
		return fmt.Errorf("%w %s: %w", errAnswerCut, path, err)
	}
	if len(msg) > maxAnswer {
		return fmt.Errorf("the answer of hub %s is longer than %d bytes", path, maxAnswer)
	}
	switch {
	case staleResponse(resp):
		return ErrStaleEpoch
	case resp.StatusCode == http.StatusUnauthorized && c.token != "":
		return ErrRevoked
	case resp.StatusCode == http.StatusGone:
		return ErrPairingGone
	case resp.StatusCode == http.StatusAccepted && op != "" && resp.Header.Get(proto.GitPendingHeader) == "1":
		return errGitPending
	case resp.StatusCode == http.StatusNoContent:
		return errNoContent
	case resp.StatusCode >= 300:
		refused := &HubError{Path: path, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg)), RetryAfter: resp.Header.Get("Retry-After")}
		if wait := namedFor(refused.RetryAfter); refused.Status == http.StatusTooManyRequests && wait > 0 {
			refused.reopens = received.Add(wait) // counted from the header, not from the end of the body
		}
		return refused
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
func (c *Client) Lease(ctx context.Context, codexOnly bool) (*proto.Run, error) {
	var out proto.Run
	ok, err := c.postMaybe(ctx, proto.PathLease, proto.LeaseRequest{CodexOnly: codexOnly}, &out)
	if err != nil || !ok {
		return nil, err
	}
	return &out, nil
}

// reportOnce sends one report of a run once.
func (c *Client) reportOnce(ctx context.Context, runID string, rep *proto.Report) (*proto.ReportReply, error) {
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

// maxAnswer is the longest answer of the hub that is read. A leased review carries
// every settled decision of its task; the hub keeps a run in at most 16 MiB, and
// JSON escapes some of that.
const maxAnswer = 64 << 20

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
	// RetryAfter is the header of that name, the seconds that a limit still holds.
	RetryAfter string
	reopens    time.Time // of a 429 that was received: when the named time ends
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
