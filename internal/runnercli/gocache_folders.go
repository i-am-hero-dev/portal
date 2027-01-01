package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// Keeping the machine's own Go build cache small. Many sessions build many commits: that
// adds up to 16 GB an hour, and Go drops an entry only after five days without use.
//
// A build fails when an entry that it has found goes away, and nothing on the disk says
// which ones it found. So the runner removes nothing in a cache that is in use. It keeps numbered
// folders, <GoCacheDir>/builds/<n>. When the current one is full, a new one gets hard links
// to the entries used last, and the Go setting GOCACHE moves on to it: builds that run keep
// the old folder, new ones take the new one. An old folder goes as a whole, when no build
// that may have opened it runs any more (gocache_users.go, gocache_retire.go).
//
// The limit is for all folders together. It cannot be strict: what running builds hold and
// write is on the disk until they end.

// goCacheFolders moves the cache from folder to folder.
type goCacheFolders struct {
	dir   string // GoCacheDir, "" = switched off
	limit int64  // bytes, 0 = switched off
	file  string // of the cacheState
	env   func(ctx context.Context) (goEnv, error)
	users cacheUsers
	stay  time.Duration // cacheStay
	// failed: no new folder is made before this, the setting could not be changed.
	failed time.Time
	// unsaved is the state when it could not be stored.
	unsaved *cacheState
	copyTurns
	setting
}

// setting is how tests get between two steps: before the Go settings are replaced, after
// the index of an old folder went, after the builds were listed again, and after each part
// of the removal.
type setting struct {
	written                    func()
	unindexed, listed, cleared testStep
}

// cacheLook is what one look at the cache found and did, in bytes on the disk.
type cacheLook struct {
	total, current int64 // after the removal, before the move
	peak           int64 // the total before the removal
	movedTo        string
	removed        []string
	folders        int
	oldest         *cacheUser // the oldest build that holds a folder the cache has left
	holder         *cacheUser // the oldest build that used the current one when the look began
	foreign        bool       // the owner set a GOCACHE of their own meanwhile
	over           bool       // switched off, and nothing is left to do
	busy           bool       // another runner looks right now, nothing was done
	forgotten      bool       // the state and its copy got lost, and the old GOCACHE with them
}

// moveAt is the size at which the cache moves on, fill what the new folder takes over. The
// rest up to the limit is for what the builds that run hold in old folders.
func (g *goCacheFolders) moveAt() int64 { return g.limit / 8 * 5 }
func (g *goCacheFolders) fill() int64   { return g.limit / 2 }

// least is what a new folder may take over also when the disk is short: something else
// fills it, and builds from an empty cache would write it all again.
func (g *goCacheFolders) least() int64 { return g.limit / 8 }

const (
	// cacheStay is how long a folder stays at least after the cache moved on, for tools
	// that nobody knows here and that still read what a go command showed them.
	cacheStay = 50 * time.Second
	// moveAgain is the pause after a move that failed.
	moveAgain = 10 * time.Minute
)

var errBuildsUnknown = errors.New("not known which builds run")

// look removes the old folders that nobody uses and moves the cache on when it is time.
// need is how many bytes the disk is short of. Switched off, it puts the old GOCACHE back
// and only removes.
func (g *goCacheFolders) look(ctx context.Context, need int64, now time.Time) (l cacheLook, err error) {
	begun := time.Now()
	at := func() time.Time { return now.Add(time.Since(begun)) }
	unlock, err := g.lock()
	if err != nil || unlock == nil {
		l.busy = err == nil
		return l, err
	}
	defer unlock()
	env, err := g.env(ctx)
	if err != nil {
		return l, err
	}
	dir := g.dir
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	st := g.unsaved
	if st == nil {
		if st, err = loadCacheState(g.file); err != nil {
			return l, err
		}
	}
	lost := st == nil
	if lost {
		if st, err = beginCacheState(dir, env); err != nil || st == nil {
			l.over = err == nil
			return l, err
		}
	}
	// Another GoCacheDir: switched off for the one before, and then begun anew.
	off := g.limit <= 0 || st.Dir != dir
	set := &goSetting{file: env.file, written: g.written}
	if _, serr := os.Lstat(st.builds()); serr == nil && !insideDir(st.Dir, st.builds()) {
		return l, fmt.Errorf("%s has to be a folder of its own, not a link", st.builds())
	}
	mine := st.numbered(env.cache)
	l.forgotten = lost && mine && st.WasPath == ""
	l.foreign = !mine && env.set != st.Was
	if off && mine {
		if err = set.put(env.set, st.Was); err != nil {
			return l, err
		}
		if env, err = g.env(ctx); err != nil {
			return l, err
		}
	}
	if err = st.settle(env.cache, lost, at()); err != nil {
		return l, err
	}
	serr := g.save(st, off) // a full disk must not keep the old folders on it
	sizes, merr := measureCaches(ctx, st, env.cache)
	l.measured(&sizes)
	l.peak = l.total
	g.begin(ctx)
	rerr := errors.Join(merr, g.remove(ctx, st, env.cache, off, &l, at))
	left := slices.ContainsFunc(st.Folders, func(f cacheFolder) bool { return st.numbered(f.Path) })
	switch {
	case off && !left && rerr == nil:
		l.over = true
		return l, g.forget(st)
	case off, l.foreign, serr != nil, ctx.Err() != nil, errors.Is(rerr, errBuildsUnknown), at().Before(g.failed):
		if serr == nil {
			serr = g.save(st, off)
		}
		return l, errors.Join(rerr, serr)
	}
	if len(l.removed) > 0 || g.waited || merr != nil { // builds went on meanwhile
		if sizes, merr = measureCaches(ctx, st, env.cache); merr != nil {
			return l, errors.Join(rerr, merr, g.save(st, false))
		}
		l.measured(&sizes)
	}
	return l, errors.Join(rerr, g.move(ctx, st, set, env, need, &sizes, &l, at))
}

func (l *cacheLook) measured(m *cacheSizes) {
	l.total, l.current, l.folders = m.total, m.current, m.folders
}

// remove takes away the old folders that no build uses.
func (g *goCacheFolders) remove(ctx context.Context, st *cacheState, current string, off bool, l *cacheLook, at func() time.Time) error {
	var trouble cacheTrouble
	half, err := os.ReadDir(st.builds()) // of a runner that was stopped
	if !errors.Is(err, fs.ErrNotExist) {
		trouble.add(err)
	}
	for _, d := range half {
		if path := filepath.Join(st.builds(), d.Name()); cacheHalf.MatchString(d.Name()) && insideDir(st.Dir, path) {
			trouble.add(os.RemoveAll(path))
		}
	}
	users, err := g.users.now(ctx, at())
	if err != nil {
		return errors.Join(errBuildsUnknown, err, trouble.err())
	}
	gone := map[string]bool{}
	for i := range st.Folders {
		f := &st.Folders[i]
		if f.Path == current {
			var in cacheLook
			in.hold(f, users)
			l.holder = in.oldest
			continue
		}
		if !st.numbered(f.Path) && f.Path != st.WasPath {
			gone[f.Path] = true // the owner's, set by hand for a while
			continue
		}
		// Only a Go build cache in GoCacheDir is ever removed.
		if _, cerr := goCacheRoot(f.Path); errors.Is(cerr, fs.ErrPermission) || errors.Is(cerr, syscall.EIO) || errors.Is(cerr, syscall.EMFILE) {
			trouble.add(cerr) // it cannot be read right now
		} else if cerr != nil || !insideDir(st.Dir, f.Path) {
			gone[f.Path] = f.Path != st.WasPath
		} else {
			ended, gerr := g.retire(ctx, st, f, users, off, l, at)
			trouble.add(gerr)
			gone[f.Path] = ended && f.Path != st.WasPath
		}
	}
	st.Folders = slices.DeleteFunc(st.Folders, func(f cacheFolder) bool { return gone[f.Path] })
	return trouble.err()
}

// move fills a new folder and makes it the current one when it is time.
func (g *goCacheFolders) move(ctx context.Context, st *cacheState, set *goSetting, env goEnv, need int64, m *cacheSizes, l *cacheLook, at func() time.Time) error {
	current, root, files, trouble := env.cache, m.root, m.files, m.trouble
	fill := g.fill()
	if need > 0 {
		fill = max(g.least(), min(fill, l.current-need))
	}
	plan := planCache(root, files, fill, at())
	full := l.current >= g.moveAt() && plan.dropped >= g.limit/16 // else it would be full again at once
	expired := plan.expired > 0 && at().Sub(st.folder(current).Since) >= hostCacheRest
	if !full && !expired && (need <= 0 || plan.dropped == 0) {
		return errors.Join(trouble.err(), g.save(st, false))
	}
	trouble.add(renewOutputs(files)) // reads every action: seconds in a full cache
	plan = planCache(root, files, fill, at())
	st.Last++
	next := filepath.Join(st.builds(), strconv.Itoa(st.Last))
	st.Folders = append(st.Folders, cacheFolder{Path: next, Since: at()})
	if err := g.save(st, false); err != nil {
		return errors.Join(err, trouble.err())
	}
	ferr := fillCache(ctx, root, next, plan.keep)
	if _, serr := os.Stat(next); serr != nil {
		return errors.Join(ferr, trouble.err()) // the current one stays
	}
	trouble.add(ferr)
	if err := set.put(env.set, next); err != nil {
		g.failed = at().Add(moveAgain)
		return errors.Join(err, trouble.err())
	}
	st.folder(current).Until = at()
	l.movedTo = filepath.Base(next)
	l.folders++
	users, err := g.users.now(ctx, at())
	trouble.add(err)
	l.hold(st.folder(current), users) // it may have ended before the next look
	return errors.Join(trouble.err(), g.save(st, false))
}
