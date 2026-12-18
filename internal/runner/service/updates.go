package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/release"
)

// ReleaseStore is the bucket the runner releases are in (the attachment R2
// bucket): the manifest is read from it and binaries are handed out as
// short-lived links.
type ReleaseStore interface {
	Get(ctx context.Context, key string) ([]byte, error)
	URL(ctx context.Context, key, name string, inline bool) (string, error)
}

// manifestTTL is how long a read manifest is reused: every runner says
// hello every 30 s, and a new release may reach them a minute late.
const manifestTTL = time.Minute

// Updates tells runners about a newer release. Without a store (the
// open-source build, no R2) it is nil and no update is ever offered.
type Updates struct {
	store ReleaseStore
	log   *zap.Logger

	mu      sync.Mutex
	cached  *release.Manifest
	readAt  time.Time
	timeFn  func() time.Time
	lastErr string
}

// NewUpdates creates the update source.
func NewUpdates(store ReleaseStore, log *zap.Logger) *Updates {
	return &Updates{store: store, log: log, timeFn: time.Now}
}

// For returns the update for a runner on platform that runs version, or nil
// when there is none: no release yet, the same version, or no binary for
// that platform. Whether the release is newer than the runner's own build is
// for the runner to decide (it knows its commit time); the runner also
// checks the signature, so nothing here has to be trusted.
func (u *Updates) For(ctx context.Context, platform, version string) *release.Update {
	if u == nil || platform == "" {
		return nil
	}
	m := u.manifest(ctx)
	if m == nil {
		return nil
	}
	// Let a release settle: a deploy right after it replaces it, and runners
	// restart once instead of after every deploy. While the newest release
	// settles, the newest older one that has settled is offered, so a burst
	// of deploys never keeps runners waiting for longer than an hour.
	m = m.Offered(u.timeFn(), version)
	if m == nil {
		return nil
	}
	return u.offer(ctx, m, platform)
}

// Latest returns the newest release for platform whatever the caller runs,
// and without the settle wait: a machine installing the CLI (the plugin's
// wrapper script) wants the newest binary now. nil when there is no release
// or no binary for that platform. The caller checks sha256 (and may check
// the signature) itself.
func (u *Updates) Latest(ctx context.Context, platform string) *release.Update {
	if u == nil || platform == "" {
		return nil
	}
	m := u.manifest(ctx)
	if m == nil {
		return nil
	}
	return u.offer(ctx, m, platform)
}

// offer turns a manifest into the update for one platform: the file's
// checksum and signature plus a short-lived download link.
func (u *Updates) offer(ctx context.Context, m *release.Manifest, platform string) *release.Update {
	f, ok := m.Files[platform]
	if !ok {
		return nil
	}
	link, err := u.store.URL(ctx, f.Key, "iamhero", false)
	if err != nil {
		u.log.Warn("runner release link", zap.String("key", f.Key), zap.Error(err))
		return nil
	}
	return &release.Update{Version: m.Version, CommitTime: m.CommitTime, Platform: platform, URL: link, SHA256: f.SHA256, Sig: f.Sig}
}

// manifest reads latest.json, at most once per manifestTTL. A missing or
// broken manifest means no update; it is logged once per distinct error.
func (u *Updates) manifest(ctx context.Context) *release.Manifest {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.readAt.IsZero() && u.timeFn().Sub(u.readAt) < manifestTTL {
		return u.cached
	}
	u.readAt = u.timeFn()
	data, err := u.store.Get(ctx, release.ManifestKey)
	var m release.Manifest
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err != nil {
		// No release published yet is normal; anything else is worth a line.
		if msg := err.Error(); msg != u.lastErr && !strings.Contains(msg, "does not exist") {
			u.log.Warn("runner release manifest", zap.Error(err))
			u.lastErr = msg
		}
		u.cached = nil
		return nil
	}
	u.cached, u.lastErr = &m, ""
	return u.cached
}
