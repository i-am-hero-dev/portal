package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"
)

var stopCodexDaemon = stopDaemon // tests never reach the real service manager

// retireDaemons stops each daemon from before the higher limit that takes no new session and
// has no saved one. No session is given such a daemon, so an unused one stays unused.
func retireDaemons(ctx context.Context, data string, log *zap.Logger, stop func(context.Context, string) error) {
	if !daemonLaunch.TryLock() {
		return // a daemon is starting, and a cleanup does not wait for that: the next look does it
	}
	defer daemonLaunch.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	base := filepath.Join(data, "codex")
	current, err := os.ReadFile(filepath.Join(base, "current"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("retire Codex daemons", zap.Error(err))
		}
		return
	}
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	if err != nil {
		log.Warn("retire Codex daemons", zap.Error(err))
		return
	}
	rows, damaged := reg.Load()
	if len(damaged) > 0 {
		log.Warn("Codex daemons stay: a saved session cannot be read", zap.Int("rows", len(damaged)))
		return // such a row may name any of them
	}
	used := map[string]bool{strings.TrimSpace(string(current)): true}
	for i := range rows {
		used[rows[i].Spec.Options["daemon"]] = true
	}
	dirs, err := os.ReadDir(base)
	if err != nil {
		log.Warn("retire Codex daemons", zap.Error(err))
		return
	}
	for _, d := range dirs {
		instance := d.Name()
		if used[instance] || !daemonInstance.MatchString(instance) || ctx.Err() != nil {
			continue
		}
		if _, err = os.Stat(filepath.Join(base, instance, filesRaised)); !errors.Is(err, os.ErrNotExist) {
			continue // one with the higher limit may have a session that is not saved yet
		}
		if err = retireDaemon(ctx, data, instance, stop); err != nil {
			log.Warn("retire a Codex daemon", zap.String("instance", instance), zap.Error(err))
			continue
		}
		log.Info("retired a Codex daemon", zap.String("instance", instance))
	}
}

func retireDaemon(ctx context.Context, data, instance string, stop func(context.Context, string) error) error {
	path, err := codexSocket(data, instance)
	if err != nil {
		return err
	}
	if err = stop(ctx, "dev.iamhero.codex."+instance); err != nil {
		// The job of a daemon that has ended is often gone already.
		probe := probeDaemon(ctx, path)
		if !errors.Is(probe, syscall.ECONNREFUSED) && !errors.Is(probe, os.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(filepath.Dir(path))
}
