package runnercli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The worktree of a review in an open session. start_review names its folder after the
// review (proto.ReviewTree), and the folder goes when that review has ended, however it
// ended: the hub says so in the answer to a hello. What the reviewer left in it, mostly
// a test that shows a fault, is kept as a patch for some days.

const (
	reviewLeftDir  = "review-leftovers" // in the runner's data folder
	reviewLeftKeep = 7 * 24 * time.Hour
	reviewLeftMax  = 20 << 20 // a tree with a larger patch stays
)

var reviewTreeName = regexp.MustCompile(`^` + proto.ReviewTreePrefix + `([0-9a-f]{24})(-[A-Za-z0-9._-]+)?$`)

// gitlink matches a repository inside the worktree in the output of git diff --raw.
var gitlink = regexp.MustCompile(`(?m)^:[0-7]{6} 160000 `)

type reviewTrees struct {
	oldWorktrees
	leftDir string
	told    map[string]string // folder -> why it stayed, as last logged
}

// newReviewTrees returns nil when the owner did not turn the removal of worktrees on.
func newReviewTrees(cfg *Config, log *zap.Logger) *reviewTrees {
	if !cfg.DropOldWorktrees {
		return nil
	}
	return &reviewTrees{oldWorktrees: *newOldWorktrees(cfg, log), leftDir: filepath.Join(cfg.DataDir, reviewLeftDir), told: map[string]string{}}
}

type reviewTree struct{ review, path, checkout string }

// list finds the worktrees of reviews.
func (r *reviewTrees) list(ctx context.Context) (out []reviewTree) {
	if r == nil {
		return nil
	}
	for _, checkout := range r.checkouts {
		text, err := Git(ctx, checkout, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			continue // the hourly look at the worktrees reports it
		}
		for _, path := range detachedWorktrees(text) {
			if m := reviewTreeName.FindStringSubmatch(filepath.Base(path)); m != nil && r.underTemp(path) {
				out = append(out, reviewTree{review: m[1], path: path, checkout: checkout})
			}
		}
	}
	return out
}

func reviewsOf(trees []reviewTree) (ids []string) {
	for _, t := range trees {
		if !slices.Contains(ids, t.review) {
			ids = append(ids, t.review)
		}
	}
	return ids
}

// drop removes the trees of the ended reviews. One that a program still uses, or whose
// content cannot be saved, stays until a later hello.
func (r *reviewTrees) drop(ctx context.Context, trees []reviewTree, ended []string) {
	trees = slices.DeleteFunc(slices.Clone(trees), func(t reviewTree) bool { return !slices.Contains(ended, t.review) })
	if len(trees) == 0 {
		return
	}
	used, err := r.inUse(ctx)
	if err != nil {
		r.log.Warn("worktrees of ended reviews stay: not known what is in use", zap.Error(err))
		return
	}
	for _, t := range trees {
		err := errors.New("a program works in it")
		var saved string
		if !strings.Contains(used, realPath(t.path)) && !strings.Contains(used, t.path) {
			saved, err = r.dropOne(ctx, t)
		}
		if err == nil {
			delete(r.told, t.path)
			r.log.Info("removed the worktree of an ended review", zap.String("folder", t.path), zap.String("changes", saved))
		} else if r.told[t.path] != err.Error() {
			r.told[t.path] = err.Error()
			r.log.Warn("the worktree of an ended review stays", zap.String("folder", t.path), zap.Error(err))
		}
	}
	r.forget()
}

// dropOne removes one tree and returns the patches with its changes, "" without any.
func (r *reviewTrees) dropOne(ctx context.Context, t reviewTree) (saved string, err error) {
	loose, err := Git(ctx, t.path, "rev-list", "--count", "HEAD", "--not", "--branches", "--tags", "--glob=refs/remotes/*")
	if err != nil {
		return "", err
	}
	if loose != "0" {
		return "", errors.New("it has commits that are on no branch")
	}
	work, err := workIn(ctx, t.path)
	if err != nil {
		return "", err
	}
	patches, err := r.save(ctx, t.path, work)
	if err != nil {
		return "", err
	}
	return strings.Join(patches, " "), r.remove(ctx, t, work)
}

// treeWork is what a worktree holds, as ids of git trees: the commit, what is staged,
// and all files there are. A file can be in the second only, or in another version.
type treeWork struct{ head, staged, all string }

// workIn reads it without a change to the worktree's own index.
func workIn(ctx context.Context, path string) (w treeWork, err error) {
	if w.head, err = Git(ctx, path, "rev-parse", "HEAD^{tree}"); err != nil {
		return w, err
	}
	if w.staged, err = Git(ctx, path, "write-tree"); err != nil {
		return w, err
	}
	index, err := Git(ctx, path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return w, err
	}
	written, err := os.Stat(index)
	if err != nil {
		return w, err
	}
	text, err := os.ReadFile(index) //nolint:gosec // the index of the owner's worktree
	if err != nil {
		return w, err
	}
	dir, err := os.MkdirTemp("", "iamhero-index-")
	if err != nil {
		return w, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	own := filepath.Join(dir, "index")
	if err = os.WriteFile(own, text, 0o600); err != nil { //nolint:gosec // in a folder made above
		return w, err
	}
	// Git reads a file anew when it is not older than the index. A copy with a later time
	// would hide a change of the same size made in the second of the checkout.
	if err = os.Chtimes(own, written.ModTime(), written.ModTime()); err != nil {
		return w, err
	}
	env := []string{"GIT_INDEX_FILE=" + own}
	if _, err = GitEnv(ctx, path, env, "add", "--all"); err != nil {
		return w, err
	}
	w.all, err = GitEnv(ctx, path, env, "write-tree")
	return w, err
}

// save writes the changes as patches against the commit: all files, and what is staged
// when that is something else.
func (r *reviewTrees) save(ctx context.Context, path string, w treeWork) (saved []string, err error) {
	for _, p := range []struct{ tree, name string }{{w.all, ".patch"}, {w.staged, ".staged.patch"}} {
		if p.tree == w.head || p.name == ".staged.patch" && w.staged == w.all {
			continue
		}
		raw, err := Git(ctx, path, "diff", "--raw", "--no-renames", w.head, p.tree)
		if err != nil {
			return nil, err
		}
		if gitlink.MatchString(raw) {
			return nil, errors.New("it has a git repository inside, which a patch cannot hold")
		}
		patch, err := gitBytes(ctx, path, reviewLeftMax, "diff", "--binary", w.head, p.tree)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(r.leftDir, 0o700); err != nil {
			return nil, err
		}
		file := filepath.Join(r.leftDir, filepath.Base(path)+p.name)
		if err = os.WriteFile(file, patch, 0o600); err != nil {
			return nil, err
		}
		saved = append(saved, file)
	}
	return saved, nil
}

// remove takes the tree away when it still holds just what was saved. If not, the next
// hello saves it anew.
func (r *reviewTrees) remove(ctx context.Context, t reviewTree, saved treeWork) error {
	now, err := workIn(ctx, t.path)
	if err != nil {
		return err
	}
	if now != saved {
		return errors.New("it is being changed")
	}
	if err = noRepoInside(t.path); err != nil {
		return err
	}
	args := []string{"worktree", "remove", t.path}
	if saved.all != saved.head || saved.staged != saved.head {
		args = []string{"worktree", "remove", "--force", t.path}
	}
	_, err = Git(ctx, t.checkout, args...)
	return err
}

// forget removes the patches older than reviewLeftKeep.
func (r *reviewTrees) forget() {
	files, err := os.ReadDir(r.leftDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.log.Warn("read the patches of ended reviews", zap.Error(err))
		}
		return
	}
	for _, f := range files {
		info, err := f.Info()
		if err != nil || time.Since(info.ModTime()) < reviewLeftKeep {
			continue
		}
		if err = os.Remove(filepath.Join(r.leftDir, f.Name())); err != nil {
			r.log.Warn("remove an old patch of a review", zap.Error(err))
		}
	}
}
