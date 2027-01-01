// Package prodcheck runs the HTTP check of a @prod scenario (HERO-145):
// GET an https URL with the safe client (no private addresses, checked again
// at dial time; no redirects; no cookies or auth), then compare the status
// and body with what the scenario expects.
package prodcheck

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/utc"
)

// Limits from the task: 10 s per request, at most 1 MB of body read.
const (
	Timeout  = 10 * time.Second
	MaxBody  = 1 << 20
	agentStr = "iamhero-prod-check/1"
)

// Checker runs checks with one HTTP client.
type Checker struct {
	Client *http.Client
	Now    func() time.Time
	// Validate is the static URL rule (https, public host); tests swap it to
	// reach an httptest server. The safe client re-checks at dial time.
	Validate func(string) error
}

// New is a Checker on the safe client.
func New() *Checker {
	return &Checker{Client: safehttp.NewClient(Timeout), Now: utc.Now, Validate: safehttp.ValidateWebhookURL}
}

// Run checks one scenario. It never returns an error: a failed request is a
// failed check, with the reason stored for the owner.
func (c *Checker) Run(ctx context.Context, scenarioID string, spec model.ProdSpec) model.ProdCheck {
	res := model.ProdCheck{ScenarioID: scenarioID, URL: spec.URL, At: c.Now()}
	if err := c.Validate(spec.URL); err != nil {
		res.Reason = err.Error()
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, http.NoBody)
	if err != nil {
		res.Reason = "bad request: " + err.Error()
		return res
	}
	req.Header.Set("User-Agent", agentStr)
	start := c.Now()
	resp, err := c.Client.Do(req)
	if err != nil {
		res.Reason = "request failed: " + err.Error()
		return res
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	res.DurationMs = c.Now().Sub(start).Milliseconds() // time to the whole body, as the owner waits for it
	res.Status = resp.StatusCode
	res.Bytes = len(body)
	res.ContentType = resp.Header.Get("Content-Type")
	res.Excerpt = excerpt(body)
	if err != nil {
		res.Reason = "reading the body failed: " + err.Error()
		return res
	}
	res.Pass, res.Reason = judge(spec, resp.StatusCode, string(body))
	return res
}

// judge compares the response with the expectations; reason says what is off.
func judge(spec model.ProdSpec, status int, body string) (pass bool, reason string) {
	var miss []string
	if spec.Status != 0 && status != spec.Status {
		miss = append(miss, fmt.Sprintf("status %d, expected %d", status, spec.Status))
	}
	if spec.Body != "" && !strings.Contains(body, spec.Body) {
		miss = append(miss, fmt.Sprintf("the body does not contain %q", spec.Body))
	}
	return len(miss) == 0, strings.Join(miss, "; ")
}

// excerpt is the start of the body as valid UTF-8, at most ExcerptChars runes.
func excerpt(b []byte) string {
	s := strings.ToValidUTF8(string(b[:min(len(b), 4*model.ExcerptChars)]), "")
	if utf8.RuneCountInString(s) > model.ExcerptChars {
		s = string([]rune(s)[:model.ExcerptChars])
	}
	return strings.TrimSpace(s)
}
