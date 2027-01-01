package runnercli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"go.uber.org/zap"
)

// The agent's Go build cache. Inside a Docker box the home folder is a
// tmpfs, so a cache there would eat the box's memory and start empty every
// run. Each run gets its own cache folder on the runner's disk instead,
// made as a copy of the shared Linux cache (an APFS clone: instant, no
// space until a file changes). The agent writes only its copy; the shared
// cache is filled by the runner from the owner's checkouts, never from a
// run, so one run cannot plant build output for the next.
//
// The run's folder holds two parts: build/ is GOCACHE and tmp/ is GOTMPDIR,
// where go build keeps its work files (the box's /tmp is a small tmpfs, and
// a tmpfs counts against the box's memory).
const agentGoCache = "/gocache" // the run's folder inside the box

// sharedGoCache is the runner's Linux build cache (the Mac's own GOCACHE
// holds darwin builds, which never match inside the box).
func sharedGoCache(dataDir string) string { return filepath.Join(dataDir, "gocache", "linux") }

func runGoCacheDir(dataDir, runID string) string {
	return filepath.Join(dataDir, "gocache", "runs", runID)
}

// runGoCache makes the run's cache folder and returns it with what removes
// it. A failed copy of the shared cache is logged and the run starts with
// an empty cache: slower, not broken.
func runGoCache(ctx context.Context, dataDir, runID string, log *zap.Logger) (dir string, drop func(), err error) {
	dir = runGoCacheDir(dataDir, runID)
	if err := os.RemoveAll(dir); err != nil {
		return "", nil, fmt.Errorf("old run cache: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", nil, fmt.Errorf("run cache folder: %w", err)
	}
	cleanup := func() {
		if err := os.RemoveAll(dir); err != nil && log != nil {
			log.Warn("remove the run's Go cache", zap.String("dir", dir), zap.Error(err))
		}
	}
	shared := sharedGoCache(dataDir)
	if _, err := os.Stat(shared); err == nil {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", nil, fmt.Errorf("run cache: %w", err)
		}
		// cp -c clones on APFS (macOS, where the runner lives); GNU cp has
		// no -c, so Linux (the verify box running these tests) copies.
		args := []string{"-cR"}
		if runtime.GOOS != "darwin" {
			args = []string{"-R"}
		}
		// #nosec G204 -- both paths are made by the runner from its config.
		if out, err := exec.CommandContext(ctx, "cp", append(args, shared, filepath.Join(dir, "build"))...).CombinedOutput(); err != nil && log != nil {
			log.Warn("copy the shared Go cache", zap.Error(err), zap.ByteString("output", out))
			_ = os.RemoveAll(dir) //nolint:errcheck // made again just below
		}
	}
	for _, sub := range []string{"build", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return "", nil, fmt.Errorf("run cache: %w", err)
		}
	}
	return dir, cleanup, nil
}
