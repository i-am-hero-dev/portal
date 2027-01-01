package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// How an old folder goes. A build that was given its path can begin at any moment, before
// it shows in the list of processes. Go finds an output only through its index entry, and a
// missing entry is no more to it than something it has to build. So the index goes first:
// all that a build has found by then stays and can be opened. Is there still no build, then
// nobody can find anything in the folder, and what was in it goes (gocache_clear.go). The
// folder itself stays, so the path is a valid cache all the time.

const (
	cacheReadme = "README"
	cacheTrim   = "trim.txt" // Go notes there when it last looked for old entries
	cacheIndex  = "-a"       // ends the name of an index entry
	// emptyStay is how long the empty cache stays.
	emptyStay = time.Hour
)

// retire empties an old folder when no build uses it, and takes the empty one away some
// time later. gone: nothing is left at the path.
func (g *goCacheFolders) retire(ctx context.Context, st *cacheState, f *cacheFolder, users []cacheUser, off bool, l *cacheLook, at func() time.Time) (gone bool, err error) {
	if l.hold(f, users) || at().Sub(f.Until) < g.stay {
		return false, nil
	}
	empty := false
	if !f.Emptied.IsZero() {
		if empty, err = isEmptyCache(f.Path); err != nil {
			return false, err
		}
	}
	if !empty { // a build can have filled it again
		if ok, derr := g.drop(ctx, f, l, at); !ok || derr != nil {
			return false, derr
		}
	}
	if !off && at().Sub(f.Emptied) < emptyStay {
		return false, nil
	}
	if users, err = g.users.now(ctx, at()); err != nil || l.hold(f, users) || !off && g.users.named[realPath(f.Path)] {
		return false, err
	}
	return dropEmpty(f.Path, st.aside(f.Path))
}

// aside is the name that a folder gets while it is removed.
func (s *cacheState) aside(path string) string {
	name := "0"
	if s.numbered(path) {
		name = filepath.Base(path)
	}
	return filepath.Join(s.builds(), name+cacheGone)
}

// drop removes what is in a folder and leaves an empty cache there. gone is false when a
// build uses the folder.
func (g *goCacheFolders) drop(ctx context.Context, f *cacheFolder, l *cacheLook, at func() time.Time) (gone bool, err error) {
	c, err := openCache(f.Path)
	if err != nil {
		return false, fmt.Errorf("empty an old cache folder: %w", err)
	}
	defer c.root.Close() //nolint:errcheck // nothing was written through it
	c.turn = g.turn
	var trouble cacheTrouble
	if err = c.dropIndex(&trouble); err == nil {
		err = c.note()
	}
	if err != nil {
		return false, fmt.Errorf("empty an old cache folder: %w", errors.Join(err, trouble.err()))
	}
	g.unindexed.call()
	users, err := g.users.now(ctx, at())
	if err != nil || l.hold(f, users) {
		return false, errors.Join(err, trouble.err())
	}
	g.listed.call()
	if gone, err = c.clear(trouble, g.cleared); err != nil {
		return false, fmt.Errorf("empty an old cache folder: %w", err)
	}
	if gone {
		f.Emptied = at()
		l.removed = append(l.removed, filepath.Base(f.Path))
	}
	return gone, nil
}

// emptyCache makes a new cache folder, as Go does, in place of what is at dir.
func emptyCache(dir string) error {
	err := os.RemoveAll(dir)
	for n := 0; n < 256 && err == nil; n++ {
		err = os.MkdirAll(filepath.Join(dir, shardName(n)), 0o755) //nolint:gosec // as Go makes it
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, cacheReadme), []byte(goCacheMark+" from the Go build system.\n"), 0o644) //nolint:gosec // as Go makes it
	}
	if err != nil {
		return fmt.Errorf("new cache folder: %w", err)
	}
	return nil
}

// isEmptyCache: a cache with no more than what every go command leaves in it.
func isEmptyCache(dir string) (bool, error) {
	names, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, d := range names {
		if d.Name() == cacheReadme || d.Name() == cacheTrim {
			continue
		}
		if !d.IsDir() {
			return false, nil
		}
		in, err := os.ReadDir(filepath.Join(dir, d.Name()))
		if err != nil || len(in) > 0 {
			return false, err
		}
	}
	return true, nil
}

// dropEmpty removes an empty cache in one step: it gets the name aside first. One that got a
// file meanwhile goes back as it is.
func dropEmpty(dir, aside string) (gone bool, err error) {
	if err = errors.Join(os.RemoveAll(aside), os.Rename(dir, aside)); err != nil {
		return false, err
	}
	if empty, err := isEmptyCache(aside); err != nil || !empty {
		return false, errors.Join(err, os.Rename(aside, dir))
	}
	return true, os.RemoveAll(aside)
}
