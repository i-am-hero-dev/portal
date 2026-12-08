package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProxy_RefusesNonAllowed(t *testing.T) {
	p := proxy{allow: map[string]bool{"cerber.example.com:443": true}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, tc := range []struct{ method, host string }{
		{http.MethodConnect, "evil.example:443"},
		{http.MethodGet, "cerber.example.com:443"}, // plain HTTP proxying is not offered
		{http.MethodConnect, "cerber.example.com:80"},
	} {
		req := httptest.NewRequest(tc.method, "http://"+tc.host, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, tc)
	}
}
