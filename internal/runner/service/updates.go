package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/release"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// ReleaseStore is the bucket the runner releases are in (the attachment R2
// bucket): the manifest is read from it and binaries are handed out as
// short-lived links.
type ReleaseStore interface {
	URL(ctx context.Context, key, name string, inline bool) (string, error)
}

type ManifestReader interface {
	Read(context.Context) (*release.Manifest, error)
}

// Updates offers runners the last release stored by the waiter.
type Updates struct {
	store     ReleaseStore
	manifests ManifestReader
	log       *zap.Logger
	timeFn    func() time.Time
}

func NewUpdates(store ReleaseStore, manifests ManifestReader, log *zap.Logger) *Updates {
	return &Updates{store: store, manifests: manifests, log: log, timeFn: utc.Now}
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
	m := u.manifest(ctx, platform)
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
	m := u.manifest(ctx, platform)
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
		logctx.L(ctx, u.log).Warn("runner release link", zap.String("key", f.Key), zap.Error(err))
		return nil
	}
	return &release.Update{Version: m.Version, CommitTime: m.CommitTime, Platform: platform, URL: link, SHA256: f.SHA256, Sig: f.Sig}
}

// manifest is the releases that have platform. It reads only the stored manifest,
// never the object store.
func (u *Updates) manifest(ctx context.Context, platform string) *release.Manifest {
	m, err := u.manifests.Read(ctx)
	if err != nil {
		logctx.L(ctx, u.log).Warn("read stored runner manifest", zap.Error(err))
		return nil
	}
	if m == nil {
		return nil
	}
	return m.For(platform)
}
