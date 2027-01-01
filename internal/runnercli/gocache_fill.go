package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"iamhero.dev/pkg/utc"
)

const (
	// hostCacheAge is how long an entry nobody uses stays, whatever the size.
	hostCacheAge = 6 * time.Hour
	// hostCacheMark is a little over the hour after which Go renews the time of an entry
	// that it uses (mtimeInterval in cmd/go/internal/cache): an entry can have been used
	// until this long after its time.
	hostCacheMark = time.Hour + time.Minute
	// hostCacheRest is how long a folder stays the current one when only old entries have
	// to go: some pass their age every minute.
	hostCacheRest = 10 * time.Minute
)

// cachePlan is what a new folder takes over from the current one.
type cachePlan struct {
	keep []cacheFile
	// kept and dropped are the bytes that go over and that do not, expired the part of
	// the latter that nobody used for hostCacheAge.
	kept, dropped, expired int64
}

// planCache takes the entries used last, up to fill bytes. Files that are no entries, such
// as Go's own notes and the inputs that fuzzing found, go over whatever their size; only
// the programs of go run and go tool do not, Go makes them again.
func planCache(root string, files []cacheFile, fill int64, now time.Time) cachePlan {
	var p cachePlan
	var entries []cacheFile
	for _, f := range files {
		rel, err := filepath.Rel(root, f.path)
		switch {
		case f.entry:
			entries = append(entries, f)
		case err != nil || goCacheEntry.MatchString(filepath.Base(filepath.Dir(rel))):
			p.dropped += f.size
		default:
			p.keep = append(p.keep, f)
			p.kept += f.size
		}
	}
	slices.SortStableFunc(entries, func(a, b cacheFile) int { return cmp.Or(b.used.Compare(a.used), cmp.Compare(a.path, b.path)) })
	old := now.Add(-hostCacheAge - hostCacheMark)
	full := false
	for _, f := range entries {
		expired := !f.used.After(old)
		if full = full || expired || p.kept+f.size > fill; full {
			p.dropped += f.size
			if expired {
				p.expired += f.size
			}
			continue
		}
		p.keep = append(p.keep, f)
		p.kept += f.size
	}
	return p
}

// renewOutputs gives an output the time of the newest action that names it: Go does not
// renew an output that is there already when a build makes it again.
func renewOutputs(files []cacheFile) error {
	var trouble cacheTrouble
	used := map[string]time.Time{}
	for _, f := range files {
		if !f.entry || !strings.HasSuffix(f.path, "-a") {
			continue
		}
		out, err := outputOf(f.path)
		trouble.add(err)
		if f.used.After(used[out]) {
			used[out] = f.used
		}
	}
	for i := range files {
		if at := used[filepath.Base(files[i].path)]; files[i].entry && at.After(files[i].used) {
			files[i].used = at
		}
	}
	return trouble.err()
}

// outputOf returns the name of the output that the -a entry at path stands for.
func outputOf(path string) (string, error) {
	text, err := os.ReadFile(path) //nolint:gosec // an entry of the owner's cache
	if err != nil {
		return "", err
	}
	return outputIn(text), nil
}

// outputIn is outputOf for the text of an entry, "" = half written, or not Go's.
func outputIn(text []byte) string {
	if f := strings.Fields(string(text)); len(f) > 2 && goCacheEntry.MatchString(f[2]+"-d") {
		return f[2] + "-d"
	}
	return ""
}

// fillCache makes the cache folder dir with hard links to the files that the plan keeps of
// root. A file that Go still writes is complete in both when it is done: it has its full
// size only then, and Go takes no other. A newer time is set back by hostCacheMark, so that
// the next use shows: what is used again goes over to the next folder too. Those set back
// keep their order, the ones used last come first.
func fillCache(ctx context.Context, root, dir string, keep []cacheFile) error {
	making := dir + cacheMaking
	if err := emptyCache(making); err != nil {
		return err
	}
	var trouble cacheTrouble
	back := utc.Now().Add(-hostCacheMark)
	for i, f := range keep {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(root, f.path)
		if err != nil {
			return err
		}
		to := filepath.Join(making, rel)
		if !f.entry {
			trouble.add(os.MkdirAll(filepath.Dir(to), 0o755)) //nolint:gosec // as Go makes it
		}
		if rel == cacheReadme {
			continue // it has its own
		}
		if err = os.Link(f.path, to); errors.Is(err, syscall.EXDEV) {
			break // on another disk: the new cache starts empty
		}
		if err == nil && f.entry {
			err = markEntry(to, f.used, back.Add(-time.Duration(i)*time.Microsecond))
		}
		trouble.add(err)
	}
	if err := os.Rename(making, dir); err != nil {
		return fmt.Errorf("new cache folder: %w", err)
	}
	return trouble.err()
}

// markEntry sets the time of an entry to its last use, but not to one after the given time.
// A build may have renewed it since it was read.
func markEntry(path string, used, latest time.Time) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.ModTime().After(used) {
		used = info.ModTime()
	}
	if used.After(latest) {
		used = latest
	}
	if used.Equal(info.ModTime()) {
		return nil
	}
	return os.Chtimes(path, used, used)
}

// cacheSizes is what measureCaches found.
type cacheSizes struct {
	total, current int64
	folders        int
	root           string      // the current folder, links resolved
	files          []cacheFile // of the current folder
	trouble        cacheTrouble
}

// measureCaches adds up all folders in Dir and the current one, a file with several names
// once.
func measureCaches(ctx context.Context, st *cacheState, current string) (m cacheSizes, err error) {
	seen := map[fileID]bool{}
	for _, f := range st.Folders {
		dir, rerr := goCacheRoot(f.Path)
		if rerr != nil || f.Path != current && !insideDir(st.Dir, f.Path) {
			continue
		}
		if f.Emptied.IsZero() {
			m.folders++
		}
		if f.Path == current {
			m.root = dir
		}
		part, werr := eachCacheFile(ctx, dir, func(c cacheFile) error {
			if f.Path == current {
				m.files = append(m.files, c)
				m.current += c.size
			}
			if !seen[c.id] {
				seen[c.id] = true
				m.total += c.size
			}
			return nil
		})
		if werr != nil {
			return m, werr
		}
		m.trouble.add(part.err())
	}
	return m, nil
}
