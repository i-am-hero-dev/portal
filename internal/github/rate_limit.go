package github

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Bounds of the wait after a rate limit. GitHub's limits renew every hour; it
// asks for at least a minute when it gives no time.
const (
	rateLimitDefault = time.Minute
	rateLimitMax     = 65 * time.Minute
)

// RateLimitError is a call that GitHub refused because of its rate limit.
type RateLimitError struct {
	msg  string
	wait time.Duration
}

func (e *RateLimitError) Error() string { return e.msg }

// RetryAfter is how long GitHub asked to wait.
func (e *RateLimitError) RetryAfter() time.Duration { return e.wait }

// rateLimited returns the error for a rate-limit answer, nil for any other.
// GitHub uses 403 both for it and for a missing permission.
func rateLimited(method, path string, resp *http.Response, body []byte, now time.Time) *RateLimitError {
	h := resp.Header
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
	case resp.StatusCode != http.StatusForbidden:
		return nil
	case h.Get("Retry-After") == "" && h.Get("X-RateLimit-Remaining") != "0" && !bytes.Contains(body, []byte("rate limit")):
		return nil
	}
	wait := rateLimitDefault
	if s, err := strconv.ParseInt(h.Get("Retry-After"), 10, 32); err == nil {
		wait = time.Duration(s) * time.Second
	} else if at, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && h.Get("X-RateLimit-Remaining") == "0" {
		wait = time.Unix(at, 0).Sub(now)
	}
	return &RateLimitError{
		msg:  fmt.Sprintf("github %s %s: %d rate limit", method, path, resp.StatusCode),
		wait: min(max(wait, time.Second), rateLimitMax),
	}
}
