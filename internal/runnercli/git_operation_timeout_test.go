package runnercli

import (
	"cmp"
	"context"
	"net/http"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/utc"
)

// answeringHub answers the sends in turn: refused for some seconds, pending, or never.
type answeringHub struct {
	answers []int         // the Retry-After of a 429, 0 = pending, -1 = no answer
	slow    time.Duration // how long the first answer takes
	stalls  int           // the status of an answer whose body never ends
	sent    int
}

type stalledBody struct{ r *http.Request }

func (b stalledBody) Read([]byte) (int, error) {
	<-b.r.Context().Done()
	return 0, b.r.Context().Err()
}

func (stalledBody) Close() error { return nil }

func (h *answeringHub) RoundTrip(r *http.Request) (*http.Response, error) {
	answer := h.answers[min(h.sent, len(h.answers)-1)]
	h.sent++
	if h.sent == 1 {
		time.Sleep(h.slow)
	}
	switch {
	case h.stalls > 0:
		return &http.Response{StatusCode: h.stalls, Header: http.Header{"Retry-After": {strconv.Itoa(cmp.Or(answer, 300))}}, Body: stalledBody{r}, Request: r}, nil
	case answer < 0:
		<-r.Context().Done()
		return nil, r.Context().Err()
	case answer == 0:
		return &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{"X-Iamhero-Git-Pending": {"1"}}, Body: http.NoBody, Request: r}, nil
	}
	return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {strconv.Itoa(answer)}},
		Body: http.NoBody, Request: r}, nil
}

// A git operation that runs out of time says "rate limit" only when a rate limit held
// its next send; a slow or pending operation keeps its timeout.
func TestPullToken_ATimeoutKeepsItsCause(t *testing.T) {
	for name, c := range map[string]struct {
		answers []int
		other   time.Duration // when another request is refused
		limited bool
	}{
		"refused for longer than the operation":  {answers: []int{300}, limited: true},
		"the pause ends with the operation":      {answers: []int{120}, limited: true},
		"another request is refused meanwhile":   {answers: []int{0}, other: 30 * time.Second, limited: true},
		"pending, never refused":                 {answers: []int{0}},
		"sent again after a refusal, no answer":  {answers: []int{5, -1}},
		"no answer while another one is refused": {answers: []int{-1}, other: 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := NewClient("http://hub.test", "paired")
				client.pause.base = &answeringHub{answers: c.answers}
				if c.other > 0 {
					time.AfterFunc(c.other, func() { client.pause.close(bucketAPI, "300") })
				}
				_, err := client.PullToken(t.Context(), "r", "acme/one")
				_, limited := rateLimited(err)
				assert.Equal(t, c.limited, limited, "%v", err)
			})
		})
	}
}

// A pause that ends with the operation, without the jitter of close, still held it; one
// that begins while a pending call waits to poll again did not time it out.
func TestPullToken_TheEdgesOfTheDeadline(t *testing.T) {
	for name, c := range map[string]struct {
		hub     answeringHub
		at      time.Duration // when another request is refused
		until   time.Duration // the end of that pause, counted from the start
		limited bool
	}{
		"the shared pause ends with the operation": {answeringHub{answers: []int{0}}, 30 * time.Second, 2 * time.Minute, true},
		"refused during the last polling delay": {answeringHub{answers: []int{0}, slow: 119700 * time.Millisecond},
			119900 * time.Millisecond, 5 * time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := NewClient("http://hub.test", "paired")
				client.pause.base = &c.hub
				until := utc.Now().Add(c.until)
				time.AfterFunc(c.at, func() {
					client.pause.mu.Lock()
					defer client.pause.mu.Unlock()
					client.pause.until[bucketAPI] = until
				})
				_, err := client.PullToken(t.Context(), "r", "acme/one")
				_, limited := rateLimited(err)
				assert.Equal(t, c.limited, limited, "%v", err)
				if !c.limited {
					assert.ErrorIs(t, err, context.DeadlineExceeded)
				}
			})
		})
	}
}
