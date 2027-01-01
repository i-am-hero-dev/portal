// Command egress-proxy is the only way out of the assistant container's
// network: an HTTP CONNECT proxy that tunnels to an allow-list of
// host:port pairs (EGRESS_ALLOW, e.g. "gateway.example.com:443,iamhero.dev:443")
// and refuses everything else. Filtering by host name works where IP
// allow-lists do not (both hosts sit behind Cloudflare's shared IPs).
// A host firewall rule (part of the deployment) drops any other traffic
// from the assistant container, so it cannot go around the proxy.
package main

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	allow := map[string]bool{}
	for _, hp := range strings.Split(os.Getenv("EGRESS_ALLOW"), ",") {
		if hp = strings.ToLower(strings.TrimSpace(hp)); hp != "" {
			allow[hp] = true
		}
	}
	if len(allow) == 0 {
		log.Error("EGRESS_ALLOW is empty")
		os.Exit(1)
	}
	addr := os.Getenv("EGRESS_ADDR")
	if addr == "" {
		addr = ":3128"
	}
	srv := &http.Server{Addr: addr, Handler: newProxy(allow, log), ReadHeaderTimeout: 10 * time.Second}
	log.Info("egress proxy listening", "addr", addr, "allow", len(allow))
	if err := srv.ListenAndServe(); err != nil {
		log.Error("listen", "err", err)
		os.Exit(1)
	}
}

// Tunnel limits (HERO-335): the proxy runs under --pids-limit 64 and
// --memory 128m, so unbounded tunnels let one client exhaust it.
const (
	// maxTunnels is how many tunnels are open at once; more get 503.
	maxTunnels = 24
	// tunnelIdle closes a tunnel that moved no bytes for this long.
	tunnelIdle = 5 * time.Minute
	// tunnelMax is the longest a tunnel lives (a long model stream fits).
	tunnelMax = 45 * time.Minute
)

type proxy struct {
	allow map[string]bool
	log   *slog.Logger
	// slots is a semaphore of open tunnels; nil = no limit (tests).
	slots chan struct{}
	idle  time.Duration
	max   time.Duration
}

func newProxy(allow map[string]bool, log *slog.Logger) proxy {
	return proxy{allow: allow, log: log, slots: make(chan struct{}, maxTunnels), idle: tunnelIdle, max: tunnelMax}
}

// idleConn pushes the connection's deadline forward on every read and write,
// so only a tunnel that is silent for idle gets closed.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(b []byte) (int, error) {
	if c.idle > 0 {
		_ = c.SetDeadline(time.Now().Add(c.idle)) //nolint:errcheck // a failed deadline only means no idle limit on a dying conn
	}
	return c.Conn.Read(b)
}

func (c idleConn) Write(b []byte) (int, error) {
	if c.idle > 0 {
		_ = c.SetDeadline(time.Now().Add(c.idle)) //nolint:errcheck // see Read
	}
	return c.Conn.Write(b)
}

// ServeHTTP accepts only CONNECT to an allowed host:port and tunnels bytes.
func (p proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := strings.ToLower(r.Host)
	if r.Method != http.MethodConnect || !p.allow[target] {
		p.log.Warn("egress denied", "method", r.Method, "target", target)
		http.Error(w, "egress not allowed", http.StatusForbidden)
		return
	}
	if p.slots != nil {
		select {
		case p.slots <- struct{}{}:
			defer func() { <-p.slots }()
		default:
			p.log.Warn("egress busy", "target", target)
			http.Error(w, "too many tunnels", http.StatusServiceUnavailable)
			return
		}
	}
	up, err := net.DialTimeout("tcp", target, 10*time.Second) //nolint:gosec // target is checked against the allow-list above
	if err != nil {
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close() //nolint:errcheck // nothing to report
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close() //nolint:errcheck // nothing to report
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close() //nolint:errcheck // client gone
		_ = up.Close()     //nolint:errcheck // client gone
		return
	}
	// Bytes the HTTP reader already took past the CONNECT line go first,
	// then the rest is read through the idle-deadline wrapper.
	pre, _ := buf.Peek(buf.Reader.Buffered()) //nolint:errcheck // Peek of already-buffered bytes cannot fail
	pre = append([]byte(nil), pre...)
	client, up = idleConn{Conn: client, idle: p.idle}, idleConn{Conn: up, idle: p.idle}
	fromClient := io.MultiReader(bytes.NewReader(pre), client)
	var once sync.Once
	closeBoth := func() { _ = client.Close(); _ = up.Close() } //nolint:errcheck // tunnel teardown
	if p.max > 0 {
		t := time.AfterFunc(p.max, func() { once.Do(closeBoth) })
		defer t.Stop()
	}
	go func() { _, _ = io.Copy(up, fromClient); once.Do(closeBoth) }() //nolint:errcheck // copy ends with the tunnel
	_, _ = io.Copy(client, up)                                         //nolint:errcheck // copy ends with the tunnel
	once.Do(closeBoth)
}
