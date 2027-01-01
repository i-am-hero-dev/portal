package main

import (
	"bufio"
	"github.com/stretchr/testify/require"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestProxy_RefusesNonAllowed(t *testing.T) {
	p := proxy{allow: map[string]bool{"gateway.example.com:443": true}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, tc := range []struct{ method, host string }{
		{http.MethodConnect, "evil.example:443"},
		{http.MethodGet, "gateway.example.com:443"}, // plain HTTP proxying is not offered
		{http.MethodConnect, "gateway.example.com:80"},
	} {
		req := httptest.NewRequest(tc.method, "http://"+tc.host, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, tc)
	}
}

// HERO-335: past maxTunnels open tunnels the proxy answers 503, not hangs.
func TestProxy_BusyWhenAllSlotsAreTaken(t *testing.T) {
	p := newProxy(map[string]bool{"gateway.example.com:443": true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.slots = make(chan struct{}, 1)
	p.slots <- struct{}{}
	req := httptest.NewRequest(http.MethodConnect, "http://gateway.example.com:443", nil)
	req.Host = "gateway.example.com:443"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

// HERO-335: a tunnel with no traffic is closed after the idle time.
func TestProxy_IdleTunnelIsClosed(t *testing.T) {
	up, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer up.Close()
	go func() {
		c, aerr := up.Accept()
		if aerr == nil {
			defer c.Close()
			time.Sleep(3 * time.Second) // silent upstream
		}
	}()
	target := up.Addr().String()
	p := newProxy(map[string]bool{target: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.idle = 200 * time.Millisecond
	srv := httptest.NewServer(p)
	defer srv.Close()

	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer c.Close()
	_, err = c.Write([]byte("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"))
	require.NoError(t, err)
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	require.NoError(t, err)
	assert.Contains(t, line, "200")
	require.NoError(t, c.SetReadDeadline(time.Now().Add(15*time.Second)))
	_, err = io.ReadAll(br) // returns once the proxy closes the tunnel
	require.NoError(t, err)
}
