package runnercli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/release"
	"iamhero.dev/pkg/version"
)

// Self-update: the hub's hello reply may name a newer release for this
// platform. The runner downloads it next to its own binary, checks the
// sha256 and the ed25519 signature against the key built into it, runs
// `<new> runner version` to see that it starts and is that version, then
// renames it over itself and asks for the same drain-and-restart that
// `iamhero install` uses: runs in progress finish first, then
// launchd or systemd start the new binary. Any failure keeps the old binary
// and shows as a doctor line on Settings → Runners.
const (
	maxBinarySize  = 300 << 20
	downloadWait   = 10 * time.Minute
	versionWait    = 15 * time.Second
	retryFailedIn  = time.Hour
	updateTempName = ".iamhero.update"
)

// Platform is GOOS/GOARCH of this binary, as releases name it.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// selfUpdate applies hub-offered updates, one at a time.
type selfUpdate struct {
	version    string
	commitTime time.Time // zero when unknown: then any other version is newer
	pubKey     string
	off        bool
	dataDir    string
	log        *zap.Logger
	// Seams for tests.
	exe        func() (string, error)
	download   func(ctx context.Context, link string) (io.ReadCloser, error)
	runVersion func(ctx context.Context, bin string) (string, error)

	mu      sync.Mutex
	busy    bool
	failed  map[string]time.Time // version → when it failed
	lastErr string
	staged  string // version renamed into place, waiting for the restart
}

func newSelfUpdate(current string, cfg *Config, log *zap.Logger) *selfUpdate {
	return &selfUpdate{
		version: current, commitTime: buildCommitTime(), pubKey: release.PublicKey,
		off: cfg.NoUpdate, dataDir: cfg.DataDir, log: log,
		exe: os.Executable, download: httpDownload, runVersion: binVersion,
		failed: map[string]time.Time{},
	}
}

// offer starts applying u in the background when it is for this machine
// and newer than what runs; otherwise it does nothing.
func (s *selfUpdate) offer(ctx context.Context, u *release.Update) {
	if s == nil || s.off || u == nil || u.Platform != Platform() || u.Version == s.version {
		return
	}
	if !s.commitTime.IsZero() && !u.CommitTime.After(s.commitTime) {
		return // this build is as new or newer (a local build): never downgrade
	}
	s.mu.Lock()
	if s.busy || s.staged == u.Version || time.Since(s.failed[u.Version]) < retryFailedIn {
		s.mu.Unlock()
		return
	}
	s.busy = true
	s.mu.Unlock()
	go func() {
		err := s.apply(ctx, u)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.busy = false
		if err != nil {
			s.failed[u.Version] = time.Now()
			s.lastErr = fmt.Sprintf("update to %s failed, still on %s: %v", u.Version, s.version, err)
			s.log.Warn("self-update failed", zap.String("to", u.Version), zap.Error(err))
			return
		}
		s.staged, s.lastErr = u.Version, ""
		s.log.Info("self-update staged: restarting on it once the runs in progress finish", zap.String("to", u.Version))
	}()
}

// apply downloads, checks and puts the new binary in place.
func (s *selfUpdate) apply(ctx context.Context, u *release.Update) error {
	if err := release.Verify(s.pubKey, u); err != nil {
		return err
	}
	exe, err := s.exe()
	if err != nil {
		return fmt.Errorf("own path: %w", err)
	}
	if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = real
	}
	tmp := filepath.Join(filepath.Dir(exe), updateTempName)
	defer func() { _ = os.Remove(tmp) }() //nolint:errcheck // gone after the rename; a leftover is overwritten next time
	if ferr := s.fetch(ctx, u, tmp); ferr != nil {
		return ferr
	}
	vctx, cancel := context.WithTimeout(ctx, versionWait)
	defer cancel()
	got, err := s.runVersion(vctx, tmp)
	if err != nil {
		return fmt.Errorf("new binary does not start: %w", err)
	}
	if got != u.Version {
		return fmt.Errorf("new binary says it is %q, expected %s", got, u.Version)
	}
	// A rename, not a copy: the running process keeps its own file.
	if err := os.Rename(tmp, exe); err != nil {
		return fmt.Errorf("put new binary in place: %w", err)
	}
	return RequestRestart(s.dataDir)
}

// fetch writes the download to tmp and checks its sha256 (the signature
// covers the sha256, so a matching digest means a signed binary).
func (s *selfUpdate) fetch(ctx context.Context, u *release.Update, tmp string) error {
	dctx, cancel := context.WithTimeout(ctx, downloadWait)
	defer cancel()
	body, err := s.download(dctx, u.URL)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()                                   //nolint:errcheck // read-only body
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755) //nolint:gosec // an executable next to our own
	if err != nil {
		return fmt.Errorf("temp file: %w", err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxBinarySize+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if n > maxBinarySize {
		return errors.New("download: larger than any runner binary")
	}
	if hex.EncodeToString(h.Sum(nil)) != u.SHA256 {
		return errors.New("download: sha256 does not match the signed release")
	}
	return nil
}

// check is the doctor line for the last failure or a staged update.
func (s *selfUpdate) check() *model.Check {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.lastErr != "":
		return &model.Check{Name: "self-update", Level: model.CheckWarn, Detail: s.lastErr, Fix: "build and run `iamhero install` by hand, or see the runner log"}
	case s.staged != "":
		return &model.Check{Name: "self-update", Level: model.CheckOK, Detail: "updated to " + s.staged + ": restarts on it once the runs in progress finish"}
	}
	return nil
}

// httpDownload fetches an https link (the hub's presigned bucket URL).
func httpDownload(ctx context.Context, link string) (io.ReadCloser, error) {
	if u, err := url.Parse(link); err != nil || u.Scheme != "https" {
		return nil, errors.New("download: not an https link")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close() //nolint:errcheck // error path
		return nil, fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// binVersion runs `<bin> runner version`.
func binVersion(ctx context.Context, bin string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "runner", "version").Output() //nolint:gosec // our own verified download
	return strings.TrimSpace(string(out)), err
}

// buildCommitTime is the commit time from the release ldflags, else the
// one stamped by `go build` in a checkout; zero if neither is there.
func buildCommitTime() time.Time {
	if t, err := time.Parse(time.RFC3339, version.CommitTime); err == nil {
		return t
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.time" {
				if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
					return t
				}
			}
		}
	}
	return time.Time{}
}
