package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"iamhero.dev/pkg/utc"
)

// timedHub answers inside a synctest bubble and notes when each call came. A call is named
// by the last element of its path and, if it has one, its operation: "approval rules". The
// report of a test job is "tests report", apart from a run's.
type timedHub struct {
	mu     sync.Mutex
	began  time.Time
	refuse map[string]string        // call → Retry-After, the first time only
	slow   map[string]time.Duration // call → the time of the answer
	reply  map[string]string
	calls  []hubCall
	cut    int // calls whose caller gave up before the answer
}

type hubCall struct {
	name    string
	at      time.Duration
	refused bool
	body    string
}

func (h *timedHub) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil { // nothing leaves on a dead context
		return nil, err
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	var q struct {
		Op string `json:"op"`
	}
	_ = json.Unmarshal(body, &q) //nolint:errcheck // a request without an operation
	name := strings.TrimSpace(path.Base(r.URL.Path) + " " + q.Op)
	if strings.Contains(r.URL.Path, "/tests/") {
		name = "tests " + name
	}
	h.mu.Lock()
	after, refused := h.refuse[name]
	delete(h.refuse, name)
	h.calls = append(h.calls, hubCall{name, utc.Now().Sub(h.began), refused, string(body)})
	slow, reply := h.slow[name], h.reply[name]
	h.mu.Unlock()
	select {
	case <-time.After(slow):
	case <-r.Context().Done():
		h.mu.Lock()
		h.cut++
		h.mu.Unlock()
		return nil, r.Context().Err()
	}
	code, header := http.StatusOK, http.Header{}
	if refused {
		code, header = http.StatusTooManyRequests, http.Header{"Retry-After": {after}}
	}
	if reply == "" {
		reply = "{}"
	}
	return &http.Response{StatusCode: code, Header: header, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
}

// taken is the calls of one name that the hub took.
func (h *timedHub) taken(name string) []time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	var at []time.Duration
	for _, c := range h.calls {
		if c.name == name && !c.refused {
			at = append(at, c.at)
		}
	}
	return at
}

func (h *timedHub) all() []hubCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// timedClient is a Client on a timedHub; call it inside synctest.Test.
func timedClient(t *testing.T) (*Client, *timedHub) {
	t.Helper()
	h := &timedHub{began: utc.Now(), refuse: map[string]string{},
		slow: map[string]time.Duration{}, reply: map[string]string{}}
	c := NewClient("http://hub.test", "ihrn_test")
	c.pause.base = h
	return c, h
}

// askAgain calls send until the hub takes it, as the loop of a sender does.
func askAgain(ctx context.Context, send func() error) error {
	for {
		err := send()
		if _, limited := rateLimited(err); !limited || ctx.Err() != nil {
			return err
		}
		time.Sleep(time.Second)
	}
}
