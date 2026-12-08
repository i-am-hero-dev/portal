// Command egress-proxy is the only way out of the assistant container's
// network: an HTTP CONNECT proxy that tunnels to an allow-list of
// host:port pairs (EGRESS_ALLOW, e.g. "cerber.example.com:443,iamhero.dev:443")
// and refuses everything else. Filtering by host name works where IP
// allow-lists do not (both hosts sit behind Cloudflare's shared IPs).
// A host firewall rule (part of the deployment) drops any other traffic
// from the assistant container, so it cannot go around the proxy.
package main

import (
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
	srv := &http.Server{Addr: addr, Handler: proxy{allow: allow, log: log}, ReadHeaderTimeout: 10 * time.Second}
	log.Info("egress proxy listening", "addr", addr, "allow", len(allow))
	if err := srv.ListenAndServe(); err != nil {
		log.Error("listen", "err", err)
		os.Exit(1)
	}
}

type proxy struct {
	allow map[string]bool
	log   *slog.Logger
}

// ServeHTTP accepts only CONNECT to an allowed host:port and tunnels bytes.
func (p proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := strings.ToLower(r.Host)
	if r.Method != http.MethodConnect || !p.allow[target] {
		p.log.Warn("egress denied", "method", r.Method, "target", target)
		http.Error(w, "egress not allowed", http.StatusForbidden)
		return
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
	var once sync.Once
	closeBoth := func() { _ = client.Close(); _ = up.Close() }  //nolint:errcheck // tunnel teardown
	go func() { _, _ = io.Copy(up, buf); once.Do(closeBoth) }() //nolint:errcheck // copy ends with the tunnel
	_, _ = io.Copy(client, up)                                  //nolint:errcheck // copy ends with the tunnel
	once.Do(closeBoth)
}
