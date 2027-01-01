package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

const (
	// hostCacheLook is the pause between two looks. Seven busy sessions write 54 GB an
	// hour, 0.9 GB in that time.
	hostCacheLook = time.Minute
	// hostCacheAgain is the pause between two moves for want of disk space.
	hostCacheAgain = 10 * time.Minute
	hostCacheTell  = 30 * time.Minute // how often a look that did nothing is logged
)

// hostGoCache keeps the machine's Go build cache below its limit, and trims it further when
// the disk it is on has less than minFreeGB free.
type hostGoCache struct {
	*goCacheFolders
	minFreeGB int
	freeGB    func(path string) (float64, error)
	log       *zap.Logger
	short     time.Time // no move for want of space before this
	tell      time.Time
	peak      int64                // the largest size since the last log line
	over      bool                 // the last look found more than the limit
	told      map[string]time.Time // when an error was logged
}

// upkeepHostGoCache looks after the cache until ctx ends. The returned channel
// closes when it stopped.
func upkeepHostGoCache(ctx context.Context, cfg *Config, log *zap.Logger) <-chan struct{} {
	done := make(chan struct{})
	h := newHostGoCache(cfg, log)
	off := h.limit <= 0
	if _, err := os.Stat(h.file); off && h.dir == "" && errors.Is(err, os.ErrNotExist) && !h.pointsAtFolder(ctx) {
		close(done)
		return done
	}
	if !off && h.dir == "" {
		log.Info("the Go build cache of this machine has no limit: goCacheDir of the runner config is not set, or no absolute path", zap.String("goCacheDir", cfg.GoCacheDir))
	}
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(hostCacheLook):
			}
			now := utc.Now()
			if !off {
				h.tellError(ctx, "remove folders of killed Go builds", sweepTmp(ctx, h.env, log, now), now)
			}
			over, err := h.keep(ctx, now)
			h.tellError(ctx, "the Go build cache", err, now)
			if over && off {
				return
			}
		}
	}()
	return done
}

// pointsAtFolder: GOCACHE is a numbered folder, although there is no state of one.
func (h *hostGoCache) pointsAtFolder(ctx context.Context) bool {
	env, err := h.env(ctx)
	_, ok := runnerFolder(env.cache)
	return err == nil && ok
}

// tellError logs an error of a step, only every hostCacheTell.
func (h *hostGoCache) tellError(ctx context.Context, what string, err error, now time.Time) {
	if err == nil || ctx.Err() != nil || now.Sub(h.told[what]) < hostCacheTell {
		return
	}
	h.told[what] = now
	h.log.Warn(what, zap.Error(err))
}

func newHostGoCache(cfg *Config, log *zap.Logger) *hostGoCache {
	dir := cfg.GoCacheDir
	if !filepath.IsAbs(dir) { // Go would refuse to work with it
		dir = ""
	}
	return &hostGoCache{
		told:      map[string]time.Time{},
		minFreeGB: cfg.MinFreeGB, freeGB: freeGB, log: log,
		goCacheFolders: &goCacheFolders{
			dir: dir, limit: int64(cfg.goCacheLimit()) << 30, file: filepath.Join(cfg.DataDir, "gocache", "host.json"),
			env: readGoEnv, users: cacheUsers{list: listProcesses}, stay: cacheStay,
			copyTurns: copyTurns{slot: copySlot, wait: turnWait},
		},
	}
}

// keep looks at the cache once. When the disk is short it asks for twice the space to keep,
// so that the next build does not bring the shortage back.
func (h *hostGoCache) keep(ctx context.Context, now time.Time) (over bool, err error) {
	var need int64
	var free float64
	if h.dir != "" && h.limit > 0 {
		if err = os.MkdirAll(filepath.Join(h.dir, cacheBuilds), 0o755); err == nil { //nolint:gosec // as Go makes its cache
			free, err = h.freeGB(h.dir)
		}
		if err != nil {
			err = fmt.Errorf("goCacheDir: %w", err)
			if st, serr := loadCacheState(h.file); serr != nil || st == nil || st.Dir == filepath.Clean(h.dir) {
				return false, errors.Join(err, serr)
			}
			_, lerr := h.look(ctx, 0, now) // the folder from before is left all the same
			return false, errors.Join(err, lerr)
		}
		h.hurry = free < float64(h.minFreeGB)
		if h.hurry && !now.Before(h.short) {
			need = int64((2*float64(h.minFreeGB) - free) * (1 << 30))
		}
	}
	started := utc.Now()
	l, err := h.look(ctx, need, now)
	if l.busy {
		return false, nil
	}
	if need > 0 && !errors.Is(err, errBuildsUnknown) {
		h.short = now.Add(hostCacheAgain)
	}
	if l.forgotten {
		h.log.Warn("the GOCACHE from before the runner's folders is not known any more: when the limit is switched off, Go's default comes back")
	}
	h.peak = max(h.peak, l.peak)
	before := h.over
	if h.over = h.limit > 0 && l.total > h.limit; h.over && l.movedTo != "" && l.holder != nil {
		l.older(l.holder) // it can have ended while the cache moved on
	}
	if l.movedTo == "" && len(l.removed) == 0 && now.Before(h.tell) && (before || !h.over) {
		return l.over, err
	}
	h.tell = now.Add(hostCacheTell)
	fields := []zap.Field{
		zap.Int64("totalMB", l.total>>20), zap.Int64("currentMB", l.current>>20), zap.Int64("peakMB", h.peak>>20), zap.Int64("limitMB", h.limit>>20),
		zap.Int("folders", l.folders), zap.String("movedTo", l.movedTo), zap.Strings("removed", l.removed),
		zap.Float64("freeGB", free), zap.Bool("diskShort", need > 0), zap.Duration("took", utc.Now().Sub(started)),
	}
	if l.oldest != nil {
		fields = append(fields, zap.String("oldestBuild", l.oldest.name+" "+l.oldest.pid), zap.Time("since", l.oldest.began))
	}
	switch {
	case l.foreign:
		h.log.Warn("GOCACHE was set by hand: the runner leaves the Go build cache alone", fields...)
	case h.over:
		h.log.Warn("the Go build cache is over its limit: running builds hold their folders", fields...)
	default:
		h.log.Info("go build cache", fields...)
	}
	h.peak = 0
	return l.over, err
}

func sweepTmp(ctx context.Context, env func(ctx context.Context) (goEnv, error), log *zap.Logger, now time.Time) error {
	e, err := env(ctx)
	if err != nil {
		return err
	}
	ps, err := exec.CommandContext(ctx, "ps", "-axo", "command=").Output()
	if err != nil {
		return fmt.Errorf("list processes: %w", err)
	}
	gone, err := sweepGoBuildTmp(e.tmp, string(ps), now)
	if len(gone) > 0 {
		log.Info("removed folders of killed Go builds", zap.Strings("removed", gone))
	}
	return err
}

// goCacheRoot resolves links in cache and makes sure that it is a Go build cache:
// nothing else is ever touched.
func goCacheRoot(cache string) (string, error) {
	root, err := filepath.EvalSymlinks(cache)
	if err != nil {
		return "", fmt.Errorf("read the cache: %w", err)
	}
	mark, err := os.ReadFile(filepath.Join(root, "README")) //nolint:gosec // the owner's GOCACHE
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read the cache: %w", err)
	}
	if !strings.HasPrefix(string(mark), goCacheMark) {
		return "", fmt.Errorf("%q is not a Go build cache", cache)
	}
	return root, nil
}
