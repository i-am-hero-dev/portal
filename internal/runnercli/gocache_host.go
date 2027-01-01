package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Reading the machine's own Go build cache, and the folders of killed builds. How the
// cache is kept small is in gocache_folders.go.

const (
	// goBuildTmpAge is when a go-build* folder counts as left by a killed build.
	// One that a running program was started from stays, however old.
	goBuildTmpAge = 2 * time.Hour
	// goCacheMark starts the README that Go puts into every build cache.
	goCacheMark = "This directory holds cached build artifacts"
)

var (
	goCacheShard = regexp.MustCompile(`^[0-9a-f]{2}$`)
	goCacheEntry = regexp.MustCompile(`^[0-9a-f]{64}-[ad]$`)
	goBuildTmp   = regexp.MustCompile(`^go-build[0-9]+$`)
	goBuildStep  = regexp.MustCompile(`^b[0-9]{3,}$`)
)

// cacheTrouble holds the files a scan could not read or remove: how many, and
// the first error. One such file must not end the scan.
type cacheTrouble struct {
	files int
	first error
}

func (t *cacheTrouble) add(err error) {
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return // it vanished meanwhile: Go trims and rewrites entries too
	}
	t.files++
	if t.first == nil {
		t.first = err
	}
}

func (t *cacheTrouble) err() error {
	if t.first == nil {
		return nil
	}
	return fmt.Errorf("%d files or folders of the cache could not be read or removed, the first: %w", t.files, t.first)
}

// cacheFile is a file in a cache.
type cacheFile struct {
	path string
	// entry: named as Go names one, <hash>-a or <hash>-d in the folder of the hash's
	// first two digits. The few programs of go run and go tool are folders instead.
	entry bool
	size  int64 // on the disk
	used  time.Time
	id    fileID
}

// fileID is the same for all hard links of a file.
type fileID struct{ dev, ino uint64 }

// eachCacheFile calls do for every regular file in the cache. One that cannot be read, or
// that do fails on, goes into the trouble and the scan goes on; err means it ended.
func eachCacheFile(ctx context.Context, root string, do func(f cacheFile) error) (trouble cacheTrouble, err error) {
	const block = 4096 // most entries are tiny, and each takes a whole block
	err = filepath.WalkDir(root, func(path string, f fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && path == root {
			return fmt.Errorf("read the cache: %w", err)
		}
		if err != nil {
			trouble.add(err)
			return nil
		}
		if f.IsDir() {
			return nil
		}
		info, err := f.Info()
		if err != nil {
			trouble.add(err)
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() {
			return nil
		}
		dir := filepath.Dir(path)
		shard := filepath.Base(dir)
		trouble.add(do(cacheFile{
			path: path, size: (info.Size() + block - 1) / block * block, used: info.ModTime(),
			id:    fileID{uint64(st.Dev), st.Ino}, //nolint:gosec,unconvert // the type differs between macOS and Linux
			entry: filepath.Dir(dir) == root && goCacheShard.MatchString(shard) && goCacheEntry.MatchString(f.Name()) && strings.HasPrefix(f.Name(), shard),
		}))
		return nil
	})
	return trouble, err
}

// sweepGoBuildTmp removes the go-build* folders in tmp (GOTMPDIR, "" = not
// set) that a killed build left, and returns them. processes is the list of
// running commands: a folder one of them runs from stays. So does a folder that
// holds anything but the step folders of a build (b001, b002, ...).
func sweepGoBuildTmp(tmp, processes string, now time.Time) ([]string, error) {
	if tmp == "" {
		return nil, nil
	}
	dirs, err := os.ReadDir(tmp)
	if err != nil {
		return nil, fmt.Errorf("read GOTMPDIR: %w", err)
	}
	var gone []string
	var failed error
	for _, d := range dirs {
		if !d.IsDir() || !goBuildTmp.MatchString(d.Name()) || strings.Contains(processes, "/"+d.Name()+"/") {
			continue
		}
		info, err := d.Info()
		if err != nil || now.Sub(info.ModTime()) < goBuildTmpAge {
			continue
		}
		if !onlyBuildSteps(filepath.Join(tmp, d.Name())) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(tmp, d.Name())); err != nil {
			failed = errors.Join(failed, fmt.Errorf("remove a build folder: %w", err))
			continue
		}
		gone = append(gone, d.Name())
	}
	return gone, failed
}

func onlyBuildSteps(dir string) bool {
	steps, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, s := range steps {
		if !s.IsDir() || !goBuildStep.MatchString(s.Name()) {
			return false
		}
	}
	return true
}
