package runnercli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Facts are what the removal rules look at for one folder.
type Facts struct {
	InRegistry bool // listed in runs.json
	IsOurs     bool // git confirms a linked worktree of that checkout
	Live       bool // a run uses it now
	Dirty      bool // uncommitted changes
	// For the automatic sweep (HERO-168):
	TaskClosed bool          // task done or cancelled
	Merged     bool          // branch merged into the default branch
	Abandoned  bool          // PR closed without merge, or task cancelled
	Idle       time.Duration // since last use
	Retention  time.Duration // per repo (Config.RetentionDays), default 7 days
	// Undelivered: why a hosted session's commits are only on this machine.
	Undelivered string
}

// Decision is the outcome: Remove, or Keep with the reason (for the log
// and the runner page, never the task).
type Decision struct {
	Remove bool
	Reason string
}

// DefaultRetention is how long an idle, merged folder stays.
const DefaultRetention = 7 * 24 * time.Hour

// Decide applies the rules. manual = the owner asked to remove this folder
// (the task and branch rules do not apply; discard allows dirty work).
func Decide(f Facts, manual, discard bool) Decision {
	switch {
	case !f.InRegistry:
		return Decision{Reason: "not in runs.json: not a folder this runner made"}
	case !f.IsOurs:
		return Decision{Reason: "git does not confirm it is a worktree of the bound checkout"}
	case f.Live:
		return Decision{Reason: "a run is using it"}
	case f.Dirty && (!manual || !discard):
		return Decision{Reason: "it has uncommitted changes"}
	case manual:
		return Decision{Remove: true, Reason: "removed by the owner"}
	case f.Undelivered != "" && !f.Merged && !f.Abandoned:
		return Decision{Reason: "commits of a hosted session are only here: " + f.Undelivered}
	case !f.TaskClosed:
		return Decision{Reason: "the task is still open"}
	case !f.Merged && !f.Abandoned:
		return Decision{Reason: "its branch is not merged"}
	case f.Idle < f.Retention:
		return Decision{Reason: fmt.Sprintf("idle %s of %s retention", f.Idle.Round(time.Hour), f.Retention)}
	}
	return Decision{Remove: true, Reason: "merged (or abandoned), closed and idle"}
}

// facts gathers the local facts of a folder (task state comes from the
// hub in the sweep; manual removal does not need it).
func (w *Workspace) facts(ctx context.Context, path string) (Facts, *Folder) {
	return w.folderFacts(ctx, path, keeperInventory(w.Cfg.DataDir))
}

func (w *Workspace) folderFacts(ctx context.Context, path string, owners []keeperOwner) (Facts, *Folder) {
	f, err := w.Reg.Find(path)
	if err != nil {
		return Facts{}, nil
	}
	out := Facts{InRegistry: true, Live: f.LiveRun != "" || keeperProtects(owners, path), Idle: w.Now().Sub(f.LastUsed), Retention: w.Cfg.RetentionFor(f.Repo), Undelivered: f.Undelivered}
	if f.Kind == KindClone {
		// An auto run's clone was written by the agent: the host never runs
		// git in it. See cloneIsOurs; its work is safe once the branch was
		// fetched into the checkout (FetchOut).
		out.IsOurs = cloneIsOurs(f)
		out.Dirty = !f.Fetched || f.Uncommitted
		out.Merged = w.merged(ctx, f)
		return out, f
	}
	list, err := Git(ctx, f.Checkout, "worktree", "list", "--porcelain")
	out.IsOurs = err == nil && (containsLine(list, "worktree "+f.Path) || containsLine(list, "worktree "+realPath(f.Path)))
	if out.IsOurs {
		st, serr := Git(ctx, f.Path, "status", "--porcelain", "--untracked-files=normal")
		// Commits on no branch go with the folder, as uncommitted changes do.
		loose, lerr := Git(ctx, f.Path, "rev-list", "--count", "HEAD", "--not", "--branches", "--tags", "--glob=refs/remotes/*")
		// What cannot be read counts as dirty.
		out.Dirty = serr != nil || st != "" || lerr != nil || loose != "0" || noRepoInside(f.Path) != nil
		out.Merged = w.merged(ctx, f)
	}
	return out, f
}

// merged: the folder's branch in the checkout is contained in the default
// branch (host git in the owner's checkout only).
func (w *Workspace) merged(ctx context.Context, f *Folder) bool {
	base, err := defaultBranch(ctx, f.Checkout)
	if err != nil {
		return false
	}
	tip := branchTip(ctx, f)
	return tip != "" && isAncestor(ctx, f.Checkout, tip, base)
}

// Remove deletes a run folder on the owner's request, after the checks.
func (w *Workspace) Remove(ctx context.Context, out io.Writer, path string, discard bool) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("path: %w", err)
	}
	facts, f := w.facts(ctx, abs)
	d := Decide(facts, true, discard)
	if !d.Remove {
		return &KeptError{Path: abs, Reason: d.Reason}
	}
	// Under the registry lock: a run that took it since the look wins.
	if ok, err := w.Reg.Reserve(f.Path); err != nil || !ok {
		return &KeptError{Path: abs, Reason: "a run is using it"}
	}
	if err := w.deleteFolder(ctx, out, f, facts.Dirty); err != nil {
		_ = w.Reg.Unreserve(f.Path) //nolint:errcheck // best effort: the delete error is the one to report
		return err
	}
	return nil
}

// deleteFolder removes a folder the rules allowed and forgets it.
func (w *Workspace) deleteFolder(ctx context.Context, out io.Writer, f *Folder, dirty bool) error {
	if f.Kind == KindClone {
		if err := os.RemoveAll(f.Path); err != nil {
			return fmt.Errorf("remove clone: %w", err)
		}
	} else {
		args := []string{"worktree", "remove", f.Path}
		if dirty {
			args = []string{"worktree", "remove", "--force", f.Path}
		}
		if _, err := Git(ctx, f.Checkout, args...); err != nil {
			return err
		}
	}
	if err := w.Reg.Drop(f.Path); err != nil {
		return err
	}
	if err := os.Remove(filepath.Dir(f.Path)); err != nil && !os.IsNotExist(err) && !strings.Contains(err.Error(), "not empty") {
		fmt.Fprintln(out, "note: could not remove", filepath.Dir(f.Path), err)
	}
	fmt.Fprintf(out, "removed %s (branch %s stays in %s)\n", f.Path, f.Branch, f.Checkout)
	return nil
}

// List prints the run folders and what the rules would say about each.
func (w *Workspace) List(ctx context.Context, out io.Writer) error {
	fs, err := w.Reg.List()
	if err != nil {
		return err
	}
	if len(fs) == 0 {
		fmt.Fprintln(out, "no run folders")
	}
	for i := range fs {
		f := &fs[i]
		facts, _ := w.facts(ctx, f.Path)
		state := "idle"
		switch {
		case facts.Live:
			state = "live " + f.LiveRun
		case facts.Dirty:
			state = "dirty"
		case facts.Merged:
			state = "merged"
		}
		fmt.Fprintf(out, "%-8s %-12s %-28s %s\n", f.TaskKey, state, f.Repo, f.Path)
	}
	return nil
}

func containsLine(s, line string) bool {
	for _, l := range strings.Split(s, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

// realPath resolves symlinks (macOS /tmp → /private/tmp), as git prints them.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// KeptError is a removal the rules refused; Reason is for the owner.
type KeptError struct{ Path, Reason string }

func (e *KeptError) Error() string { return "keeping " + e.Path + ": " + e.Reason }
