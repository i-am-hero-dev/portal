package vaultfiles

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/vaultfiles/push"
)

// countEvery: the file count in the heartbeat is refreshed this often
// (walking a big vault every minute would be waste).
const countEvery = 10

// Proxy is a running files-proxy: the HTTP server plus the heartbeat loop.
type Proxy struct {
	cfg     Config
	state   *State
	srv     *Server
	hub     *hubClient
	version string
	started time.Time
	log     *zap.Logger
}

// New builds a proxy from config and the enrollment state.
func New(cfg Config, st *State, version string, log *zap.Logger) (*Proxy, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(st.SessionKey)
	if err != nil || len(key) < 32 {
		return nil, errors.New("state: session key is broken; delete the state file and enroll again")
	}
	ks := &keyset{}
	ks.set(st.Keys)
	srv := &Server{cfg: cfg, vaultID: st.VaultID, keys: ks, sess: sessions{key: key}, usage: &usageQueue{}, notes: &noteIndex{}, log: log, now: time.Now}
	if cfg.PushGrants != "" {
		srv.push = &push.Receiver{Root: cfg.Root, Store: push.OpenStore(cfg.PushGrants), Log: log.Named("push"), Now: srv.now}
	}
	return &Proxy{cfg: cfg, state: st, srv: srv, hub: newHubClient(st.HubURL, st.Token), version: version, started: time.Now(), log: log}, nil
}

// Handler is the HTTP handler (tests, or a custom server).
func (p *Proxy) Handler() http.Handler { return p.srv.Handler() }

// Run serves until ctx ends, then shuts down: open requests get 10 s, then
// the rest (a long video stream) is closed; that is a normal stop, not an
// error. Run returns after the heartbeat loop has finished too, so a state
// save is never cut off.
func (p *Proxy) Run(ctx context.Context) error {
	hs := &http.Server{Handler: p.srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	// The address first: a proxy that serves nobody must not check in.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", p.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	ctx, stopBeat := context.WithCancel(ctx)
	defer stopBeat()
	beatDone := make(chan struct{})
	go func() { defer close(beatDone); p.beatLoop(ctx) }()
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	p.log.Info("files-proxy serving", zap.String("vault", p.state.Name), zap.String("listen", p.cfg.Listen), zap.String("root", p.cfg.Root))
	select {
	case err = <-errc:
		err = fmt.Errorf("serve: %w", err)
		stopBeat()
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if serr := hs.Shutdown(sctx); serr != nil {
			p.log.Info("closing connections still open after 10 s", zap.Error(serr))
			_ = hs.Close() //nolint:errcheck // already stopping; Close only drops what is left
		}
		cancel()
	}
	<-beatDone
	return err
}

// maxBeatWait caps the backoff while the hub is down.
const maxBeatWait = 15 * time.Minute

// nextWait is the pause before the next heartbeat: a minute while the hub
// answers, then doubling per failure up to 15 min, with ±20% jitter so many
// proxies do not all come back in the same second after a hub outage.
func nextWait(failures int, jitter float64) time.Duration {
	d := beatEvery
	for i := 0; i < failures && d < maxBeatWait; i++ {
		d *= 2
	}
	d = min(d, maxBeatWait)
	return time.Duration(float64(d) * (0.8 + 0.4*jitter))
}

// beatLoop checks in, sends queued uses and saves new keys. The hub being
// down never stops serving: the last known keys stay valid. State changes
// (reachable / unreachable / refused) are logged once, with the reason.
func (p *Proxy) beatLoop(ctx context.Context) {
	files, failures, i := 0, 0, 0
	lastErr := ""
	for {
		if i%countEvery == 0 {
			var byName map[string][]string
			files, byName = scanVault(p.cfg.Root)
			p.srv.notes.set(byName)
		}
		i++
		err := p.beat(ctx, files)
		switch {
		case err == nil && failures > 0:
			p.log.Info("hub reachable again")
			failures, lastErr = 0, ""
		case err != nil:
			failures++
			if err.Error() != lastErr {
				p.log.Warn("heartbeat failed; serving with the last known keys", zap.Error(err), zap.Int("failures", failures))
				lastErr = err.Error()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nextWait(failures, rand.Float64())): //nolint:gosec // jitter, not security
		}
	}
}

// CheckIn sends one heartbeat and the queued uses now; false when the hub
// did not accept the heartbeat.
func (p *Proxy) CheckIn(ctx context.Context) bool {
	files, _ := scanVault(p.cfg.Root)
	return p.beat(ctx, files) == nil
}

// beat sends one heartbeat, saves changed keys, then sends queued uses. A
// failed usage report puts the uses back for the next beat and does not
// count as a failed heartbeat.
func (p *Proxy) beat(ctx context.Context, files int) error {
	var out beatOut
	in := beatIn{BaseURL: p.cfg.PublicURL, Version: p.version, StartedAt: p.started, Healthy: files >= 0, Files: max(files, 0)}
	if err := p.hub.post(ctx, "/api/vaults/heartbeat", in, &out); err != nil {
		return err
	}
	if len(out.Keys) > 0 && !maps.Equal(out.Keys, p.state.Keys) {
		p.srv.keys.set(out.Keys)
		p.state.Keys = out.Keys
		if err := p.state.Save(p.cfg.StateFile); err != nil {
			p.log.Warn("save keys", zap.Error(err))
		}
	}
	if n := p.srv.usage.droppedSince(); n > 0 {
		p.log.Warn("usage queue was full; link opens not reported to the hub", zap.Int("dropped", n))
	}
	if uses := p.srv.usage.take(500); len(uses) > 0 {
		if err := p.hub.post(ctx, "/api/vaults/usage", map[string]any{"uses": uses}, nil); err != nil {
			p.srv.usage.requeue(uses)
			p.log.Debug("usage report", zap.Error(err))
		}
	}
	return nil
}
