package outcall

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"
)

// Transport is an http.RoundTripper that logs one line per request through
// Call. Set it as http.Client.Transport of a client that talks to one
// service. The line has method, host, path (never the query: magic links and
// tokens travel there), status and the request/response sizes the headers
// announce.
type Transport struct {
	// Base does the real round trip; nil means http.DefaultTransport.
	Base http.RoundTripper
	// Log receives the lines; nil means the logger set with SetDefaultLogger.
	Log *zap.Logger
	// Target names the service in the line ("github").
	Target string
	// Slow is the warn threshold; 0 means DefaultSlow.
	Slow time.Duration
	// HostOnly leaves the path out of the line. Set it for addresses a user
	// typed in (webhook URLs): their path may itself be a secret.
	HostOnly bool
}

var _ http.RoundTripper = (*Transport)(nil)

// RoundTrip performs the request and logs it.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	log := t.Log
	if log == nil {
		log = DefaultLogger()
	}
	call := Start(req.Context(), log, t.Target, req.Method, t.Slow)
	resp, err := base.RoundTrip(req)

	extra := []zap.Field{
		zap.String("host", req.URL.Host),
		zap.Int64("req_bytes", req.ContentLength),
	}
	if !t.HostOnly {
		extra = append(extra, zap.String("path", req.URL.Path))
	}
	logErr := err
	if resp != nil {
		extra = append(extra, zap.Int("status", resp.StatusCode), zap.Int64("resp_bytes", resp.ContentLength))
		// A 5xx or 429 is a failed call even though the transport succeeded;
		// only the log line is told, the caller still gets the response.
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			logErr = errors.New("http status " + strconv.Itoa(resp.StatusCode))
		}
	}
	call.End(logErr, extra...)
	return resp, err
}
