package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// Worktrees made by hand for a review or an experiment and never removed. The
// run folders of the runner are not among them: the daily sweep has those.

const (
	oldWorktreeAge   = 24 * time.Hour // untouched for this long = over
	oldWorktreeFirst = 10 * time.Minute
	oldWorktreeEvery = time.Hour
)

// oldWorktrees removes what is over from the worktrees of checkouts.
type oldWorktrees struct {
	checkouts []string
	temps     []string // only worktrees under these folders, links resolved
	// inUse lists the paths that running programs name or work in.
	inUse func(ctx context.Context) (string, error)
	log   *zap.Logger
}

// upkeepOldWorktrees looks after the worktrees every hour until ctx ends. The
// returned channel closes when it stopped.
func upkeepOldWorktrees(ctx context.Context, cfg *Config, log *zap.Logger) <-chan struct{} {
	done := make(chan struct{})
	if !cfg.DropOldWorktrees {
		close(done)
		return done
	}
	o := newOldWorktrees(cfg, log)
	go func() {
		defer close(done)
		for wait := oldWorktreeFirst; ; wait = oldWorktreeEvery {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if gone, err := o.sweep(ctx, utc.Now()); ctx.Err() == nil && (err != nil || len(gone) > 0) {
				log.Info("removed worktrees that are over", zap.Strings("removed", gone), zap.Error(err))
			}
		}
	}()
	return done
}

func newOldWorktrees(cfg *Config, log *zap.Logger) *oldWorktrees {
	o := &oldWorktrees{inUse: pathsInUse, log: log}
	for _, c := range cfg.Repos {
		o.checkouts = append(o.checkouts, c)
	}
	for _, t := range []string{os.TempDir(), "/tmp"} {
		o.temps = append(o.temps, realPath(t))
	}
	return o
}

// sweep removes the worktrees that are over and returns them.
func (o *oldWorktrees) sweep(ctx context.Context, now time.Time) (gone []string, failed error) {
	used, err := o.inUse(ctx)
	if err != nil {
		return nil, err // not known what is in use: nothing goes
	}
	for _, checkout := range o.checkouts {
		list, err := Git(ctx, checkout, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		for _, path := range detachedWorktrees(list) {
			if !o.underTemp(path) || strings.Contains(used, realPath(path)) || strings.Contains(used, path) {
				continue
			}
			if over, err := worktreeOver(ctx, path, now); err != nil || !over {
				failed = errors.Join(failed, err)
				continue
			}
			// Without --force git refuses one that was changed since the look.
			if _, err := Git(ctx, checkout, "worktree", "remove", path); err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			gone = append(gone, path)
		}
	}
	return gone, failed
}

func (o *oldWorktrees) underTemp(path string) bool {
	real := realPath(path)
	return slices.ContainsFunc(o.temps, func(t string) bool { return strings.HasPrefix(real, t+string(filepath.Separator)) })
}

// detachedWorktrees are the paths in the output of `git worktree list
// --porcelain -z` on no branch, not locked and still on the disk.
func detachedWorktrees(list string) []string {
	var out []string
	for i, entry := range strings.Split(list, "\x00\x00") {
		lines := strings.Split(strings.Trim(entry, "\x00"), "\x00")
		path, ok := strings.CutPrefix(lines[0], "worktree ")
		held := slices.ContainsFunc(lines, func(l string) bool {
			return strings.HasPrefix(l, "locked") || strings.HasPrefix(l, "prunable")
		})
		if i > 0 && ok && !held && slices.Contains(lines, "detached") { // the first one is the checkout itself
			out = append(out, path)
		}
	}
	return out
}

// worktreeOver: nothing in it was written for oldWorktreeAge, it has no changes
// and no new files, its commit is on some branch or tag, and no repository is inside.
func worktreeOver(ctx context.Context, path string, now time.Time) (bool, error) {
	touched, err := worktreeTouched(ctx, path)
	if err != nil || now.Sub(touched) < oldWorktreeAge {
		return false, err
	}
	// Without the lock git leaves the index as it is: a look changes nothing here.
	changes, err := Git(ctx, path, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
	if err != nil || changes != "" {
		return false, err
	}
	loose, err := Git(ctx, path, "rev-list", "--count", "HEAD", "--not", "--branches", "--tags", "--glob=refs/remotes/*")
	if err != nil || loose != "0" {
		return false, err
	}
	if err = noRepoInside(path); errors.Is(err, errRepoInside) {
		return false, nil
	}
	return err == nil, err
}

// worktreeTouched is when a file or folder of the worktree was last written or
// another commit was taken in it. Of git's own files only HEAD tells that: a
// plain git status writes the index, and git gc the log of every worktree.
func worktreeTouched(ctx context.Context, path string) (time.Time, error) {
	dir, err := Git(ctx, path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return time.Time{}, err
	}
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil {
		return time.Time{}, fmt.Errorf("read the worktree: %w", err)
	}
	last := head.ModTime()
	err = filepath.WalkDir(path, func(_ string, f fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir() && (f.Name() == "node_modules" || f.Name() == ".git") {
			return filepath.SkipDir
		}
		info, err := f.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(last) {
			last = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("read the worktree: %w", err)
	}
	return last, nil
}

// pathsInUse is what the running programs were started with and the folders
// they work in.
func pathsInUse(ctx context.Context) (string, error) {
	commands, err := exec.CommandContext(ctx, "ps", "-axo", "command=").Output()
	if err != nil {
		return "", fmt.Errorf("list processes: %w", err)
	}
	// lsof ends with an error when it may not look at every process. A list that
	// leaves one out does not say that a folder is free.
	folders, err := exec.CommandContext(ctx, "lsof", "-a", "-d", "cwd", "-Fn").Output()
	if err != nil || len(folders) == 0 {
		return "", fmt.Errorf("list the folders in use: %w", err)
	}
	return string(commands) + string(folders), nil
}
