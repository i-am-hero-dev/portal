package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/i-am-hero-dev/agents/providers/codex"
)

// Each daemon gets a fresh socket. A saved thread must never be resumed on
// a replacement daemon, even if its rollout is still in CODEX_HOME.
var daemonInstance = regexp.MustCompile(`^instance-[0-9]+$`)
var daemonLaunch sync.Mutex

// One daemon holds the files of every thread of the machine. The default of a launchd job,
// 256, is used up by some tens of them, and each turn then fails.
const (
	raiseFiles = `ulimit -n 10240 2>/dev/null || ulimit -n "$(ulimit -H -n)"; exec "$@"`
	// filesRaised marks an instance that was started with more open files.
	filesRaised = "files-raised"
)

// daemonArgs runs argv with the higher limit of open files.
func daemonArgs(argv ...string) []string {
	return append([]string{"/bin/sh", "-c", raiseFiles, "sh"}, argv...)
}

// currentDaemon is the instance that takes new sessions, "" = start one. A daemon from
// before the higher limit goes on with its own threads only.
func currentDaemon(ctx context.Context, data string) (string, error) {
	base := filepath.Join(data, "codex")
	buf, err := os.ReadFile(filepath.Join(base, "current"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	instance := strings.TrimSpace(string(buf))
	path, err := codexSocket(data, instance)
	if err != nil {
		return "", err
	}
	if err = probeDaemon(ctx, path); errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if _, err = os.Stat(filepath.Join(base, instance, filesRaised)); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return instance, nil
}

func codexSocket(data, instance string) (string, error) {
	if !filepath.IsAbs(data) || !daemonInstance.MatchString(instance) {
		return "", errors.New("invalid Codex daemon identity")
	}
	return filepath.Join(data, "codex", instance, "rpc"), nil
}

func probeDaemon(ctx context.Context, path string) error {
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return err
	}
	return conn.Close()
}

func ensureCodex(ctx context.Context, data string) (string, error) {
	daemonLaunch.Lock()
	defer daemonLaunch.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	base := filepath.Join(data, "codex")
	home := filepath.Join(base, "home")
	for _, dir := range []string{base, home} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return "", fmt.Errorf("private directory required for Codex: %s", dir)
		}
	}
	if instance, err := currentDaemon(ctx, data); err != nil || instance != "" {
		return instance, err
	}
	current := filepath.Join(base, "current")
	dir, err := os.MkdirTemp(base, "instance-")
	if err != nil {
		return "", err
	}
	instance := filepath.Base(dir)
	path, err := codexSocket(data, instance)
	if err != nil {
		return "", err
	}
	if len(path) > 102 {
		return "", errors.New("runner data directory too long for Codex socket")
	}
	cmd, err := codex.Daemon(ctx, "codex", home, path)
	if err != nil {
		return "", err
	}
	label := "dev.iamhero.codex." + instance
	args := daemonArgs("/usr/bin/env", "CODEX_HOME="+home, "PATH="+filepath.Dir(cmd.Path)+":/usr/local/bin:/usr/bin:/bin", cmd.Path)
	if err = os.WriteFile(filepath.Join(dir, filesRaised), nil, 0o600); err != nil {
		return "", err
	}
	if err = startUserJob(ctx, label, append(args, cmd.Args[1:]...)); err != nil {
		return "", err
	}
	for probeDaemon(ctx, path) != nil {
		select {
		case <-ctx.Done():
			return "", errors.Join(ctx.Err(), stopDaemon(ctx, label))
		case <-time.After(100 * time.Millisecond):
		}
	}
	tmp := filepath.Join(dir, "current")
	if err = os.WriteFile(tmp, []byte(instance), 0600); err == nil {
		err = os.Rename(tmp, current)
	}
	if err != nil {
		return "", errors.Join(err, stopDaemon(ctx, label))
	}
	return instance, nil
}

func stopDaemon(ctx context.Context, label string) error {
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return stopKeeperJob(stop, label)
}
