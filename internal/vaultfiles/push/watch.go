package push

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
	"go.uber.org/zap"
)

// watcher turns file system events in the included folders into "something
// changed" kicks. It carries no names on purpose: a pass compares the whole
// folder with the host, so what changed does not matter, only that
// something did. Events are a hint to run sooner; the periodic rescan is
// what makes the mirror correct (events are lost on sleep and wake, and
// when the system's queue overflows).
type watcher struct {
	w    *fsnotify.Watcher
	log  *zap.Logger
	kick chan<- struct{}
}

// startWatcher watches dir (for a folder that does not exist yet) and every
// folder below the included paths. It returns nil and logs when watching
// cannot start; the caller then relies on the rescan alone.
func startWatcher(ctx context.Context, dir string, include []string, kick chan<- struct{}, log *zap.Logger) *watcher {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		log.Warn("file watching is off, only the periodic rescan runs", zap.Error(err))
		return nil
	}
	w := &watcher{w: fw, log: log, kick: kick}
	if err = fw.Add(dir); err != nil {
		log.Warn("cannot watch the source folder", zap.String("dir", dir), zap.Error(err))
	}
	for _, inc := range include {
		w.addTree(filepath.Join(dir, filepath.FromSlash(inc)))
	}
	go w.run(ctx)
	return w
}

// addTree watches root and its sub folders, skipping hidden folders and
// links. A path that is a file is watched through its folder.
func (w *watcher) addTree(root string) {
	st, err := os.Lstat(root)
	if err != nil {
		return // not there yet; the parent watch reports its creation
	}
	if !st.IsDir() {
		w.add(filepath.Dir(root))
		return
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil //nolint:nilerr // an unreadable folder is just not watched; the rescan covers it
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			w.add(p)
		}
		return nil
	})
	if err != nil {
		w.log.Debug("walk for watches", zap.String("root", root), zap.Error(err))
	}
}

func (w *watcher) add(p string) {
	if err := w.w.Add(p); err != nil {
		// Typically the system's watch limit. Not fatal: the rescan runs.
		w.log.Warn("cannot watch a folder; changes there wait for the rescan", zap.String("path", p), zap.Error(err))
	}
}

func (w *watcher) run(ctx context.Context) {
	defer func() { _ = w.w.Close() }() //nolint:errcheck // closing a watcher at shutdown
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			if ev.Has(fsnotify.Create) {
				w.addTree(ev.Name) // a new folder needs its own watch
			}
			w.poke()
		case err, ok := <-w.w.Errors:
			if !ok {
				return
			}
			w.log.Warn("file watcher error; the next rescan catches up", zap.Error(err))
			w.poke()
		}
	}
}

// poke queues one kick; a kick already waiting is enough.
func (w *watcher) poke() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}
