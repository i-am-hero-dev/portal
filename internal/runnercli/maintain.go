package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// MirrorResult is what the daily mirror upkeep did with one mirror.
type MirrorResult struct {
	Mirror string
	Done   bool
	Reason string
	// BoxStays: the warm-up container could not be removed.
	BoxStays bool
}

// MaintainMirrors runs `git gc` on each mirror: it packs the
// objects and prunes the ones nothing reaches any more, so a mirror does not
// grow forever. Run folders are safe: worktrees keep their branches and
// index in the mirror (gc honours them), and clones have their own objects.
// An older clone may still borrow them through alternates; a
// mirror with such a clone is skipped until the sweep removed it. Mirrors
// only: the owner's own checkout is never gc'ed by the runner.
func (w *Workspace) MaintainMirrors(ctx context.Context) []MirrorResult {
	dirs, err := filepath.Glob(filepath.Join(w.Cfg.DataDir, "mirrors", "github.com", "*", "*.git"))
	if err != nil || len(dirs) == 0 {
		return nil
	}
	borrowed, err := w.borrowedMirrors()
	if err != nil {
		return []MirrorResult{{Reason: "read runs.json: " + err.Error()}}
	}
	var out []MirrorResult
	for _, dir := range dirs {
		if borrowed[dir] {
			out = append(out, MirrorResult{Mirror: dir, Reason: "an older clone still borrows its objects: skipped"})
			continue
		}
		unlock := lockMirror(dir) // no fetch or new run folder meanwhile
		_, gerr := Git(ctx, dir, "gc", "--quiet")
		unlock()
		if gerr != nil {
			out = append(out, MirrorResult{Mirror: dir, Reason: trimReason("gc failed: " + gerr.Error())})
			continue
		}
		out = append(out, MirrorResult{Mirror: dir, Done: true, Reason: "gc done"})
	}
	return out
}

// borrowedMirrors are the mirrors some registered clone borrows objects from
// (its .git/objects/info/alternates exists).
func (w *Workspace) borrowedMirrors() (map[string]bool, error) {
	fs, err := w.Reg.List()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for i := range fs {
		f := fs[i]
		if f.Kind != KindClone || !strings.HasSuffix(f.Checkout, ".git") {
			continue
		}
		if _, serr := os.Lstat(filepath.Join(f.Path, ".git", "objects", "info", "alternates")); serr == nil {
			out[f.Checkout] = true
		}
	}
	return out, nil
}
