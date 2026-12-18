// Command assistant-runner runs the task assistant inside its own
// container. It accepts turns from the hub over HTTP (127.0.0.1 only,
// shared secret), runs `claude -p` through github.com/tggo/claude-agent-go
// with at most RUNNER_CONCURRENCY at once, and streams events back.
//
// The container holds no app secrets: model calls go to the proxy in
// ANTHROPIC_BASE_URL, and the only tools allowed are the iamhero MCP ones,
// reached with a short-lived token the hub sends per turn.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	secret := takeSecret()
	if len(secret) < 24 {
		log.Error("RUNNER_SECRET must be set (24+ characters)")
		os.Exit(1)
	}
	n, _ := strconv.Atoi(os.Getenv("RUNNER_CONCURRENCY")) //nolint:errcheck // empty or bad → default below
	if n <= 0 {
		n = 3
	}
	addr := os.Getenv("RUNNER_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	s := newServer(n, log)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("POST /run", requireSecret(secret, http.HandlerFunc(s.run)))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			log.Warn("shutdown", "err", err)
		}
	}()
	log.Info("assistant runner listening", "addr", addr, "concurrency", n)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("listen", "err", err)
		stop()
		os.Exit(1) //nolint:gocritic // stop() already called; nothing else is deferred
	}
}

// requireSecret checks "Authorization: Bearer <RUNNER_SECRET>".
func requireSecret(secret string, next http.Handler) http.Handler {
	want := []byte("Bearer " + secret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// writeEvent sends one NDJSON line and flushes it to the hub.
func writeEvent(w http.ResponseWriter, ev any) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = w.Write(append(b, '\n')) //nolint:errcheck // a gone client ends the run via ctx
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// takeSecret reads RUNNER_SECRET and removes it from the environment: the
// claude child processes inherit os.Environ, and a prompt-injected turn must
// not be able to read the secret that authenticates the hub (HERO-335).
func takeSecret() string {
	secret := os.Getenv("RUNNER_SECRET")
	if err := os.Unsetenv("RUNNER_SECRET"); err != nil {
		slog.Warn("unset RUNNER_SECRET", "err", err)
	}
	return secret
}
