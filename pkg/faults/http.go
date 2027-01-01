package faults

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
)

// RoundTripFunc is a function as an http.RoundTripper, for a server in the test.
type RoundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Transport makes every call, but the caller does not get the answers that it was
// told to lose.
type Transport struct {
	t    testing.TB
	base http.RoundTripper

	mu    sync.Mutex
	rules []*rule[*http.Request]
}

var _ http.RoundTripper = (*Transport)(nil)

// NewTransport wraps base; nil means http.DefaultTransport. A fault that did not
// happen by the end of the test fails it.
func NewTransport(t testing.TB, base http.RoundTripper) *Transport {
	t.Helper()
	if base == nil {
		base = http.DefaultTransport
	}
	tr := &Transport{t: t, base: base}
	t.Cleanup(func() {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		unmet(t, "a rule of the transport", tr.rules)
	})
	return tr
}

// LoseAnswer loses the answer of the nth call from now on, counted from 1, that
// match is true for. The call itself is made. It happens once.
func (t *Transport) LoseAnswer(n int, match func(*http.Request) bool) {
	t.t.Helper()
	t.add(n, match, func() error { return fmt.Errorf("%w: the answer is lost", ErrInjected) })
}

// After runs f once, when the nth such call is answered and before the caller has
// the answer.
func (t *Transport) After(n int, match func(*http.Request) bool, f func()) {
	t.t.Helper()
	t.add(n, match, func() error { f(); return nil })
}

func (t *Transport) add(n int, match func(*http.Request) bool, act func() error) {
	t.t.Helper()
	counted(t.t, n)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rules = append(t.rules, &rule[*http.Request]{left: n, match: match, act: act})
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil { // also when base does not look
		if r.Body != nil { // a transport closes it on every way out, and base never sees it
			err = errors.Join(err, r.Body.Close())
		}
		return nil, err
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	acts := due(t.rules, r)
	t.mu.Unlock()
	var fault error
	for _, act := range acts {
		fault = errors.Join(fault, act())
	}
	if fault == nil {
		return resp, nil
	}
	if resp.Body == nil { // a server in the test may leave it out, as http.Client allows
		return nil, fault
	}
	// Read to the end: the server is through with the call before it is lost.
	_, rerr := io.Copy(io.Discard, resp.Body)
	return nil, errors.Join(fault, rerr, resp.Body.Close())
}

// Call matches the calls of a method to a path.
func Call(method, path string) func(*http.Request) bool {
	return func(r *http.Request) bool { return r.Method == method && r.URL.Path == path }
}
