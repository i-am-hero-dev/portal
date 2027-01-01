package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/pkg/utc"
)

// The agent wrote the clone's .git inside the VM (HERO-157 review). Before
// the host reads it — fetching the branch out, checking it for uncommitted
// work, taking it over — the runner makes the .git one it trusts again:
//   - no symlink anywhere in .git (a ref or object pointing at a file of
//     the host would make upload-pack read it);
//   - .git/config replaced by a minimal one (no include.path, no remotes,
//     no filters or upload-pack settings the agent planted);
//   - no .git/commondir (git would take config and refs from the folder it
//     names, whatever .git/config says);
//   - no hooks: the runner turns them off, the owner's own git does not;
//   - objects/info/alternates, when present, = only the checkout's object
//     store (an alternate to another repo on the host would leak its
//     history into the fetch and then into the PR).
// The VM is down by then (HERO-158), so nothing changes it afterwards.

// minimalGitConfig is the clone's config after it is made safe.
const minimalGitConfig = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n"

// ErrUnsafeClone: the clone's .git cannot be trusted; the run's work is
// kept on disk but not fetched or delivered.
var ErrUnsafeClone = errors.New("the agent's clone is not safe to read")

// checkoutObjects is the object store of a checkout or a bare mirror.
func checkoutObjects(checkout string) string {
	if st, err := os.Stat(filepath.Join(checkout, ".git")); err == nil && st.IsDir() { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return filepath.Join(checkout, ".git", "objects")
	}
	return filepath.Join(checkout, "objects")
}

// makeCloneSafe applies the rules above to the clone at dir.
func makeCloneSafe(dir, checkout string) error {
	gitDir := filepath.Join(dir, ".git")
	st, err := os.Lstat(gitDir) //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
	if err != nil || !st.IsDir() {
		return fmt.Errorf("%w: %s/.git is not a folder", ErrUnsafeClone, dir)
	}
	err = filepath.WalkDir(gitDir, func(p string, d fs.DirEntry, werr error) error { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		if werr != nil {
			return werr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %s", ErrUnsafeClone, p)
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", ErrUnsafeClone, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "commondir")); !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("%w: %s/commondir makes git read another folder", ErrUnsafeClone, gitDir)
	}
	if err := os.RemoveAll(filepath.Join(gitDir, "hooks")); err != nil { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("remove the clone's hooks: %w", err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(minimalGitConfig), 0o600); err != nil { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("reset the clone's config: %w", err)
	}
	// A clone made since HERO-221 has its own objects and no alternates;
	// one from before borrows from the checkout and keeps that (and only
	// that) alternate. An alternates file the agent added is reset the same.
	alt := filepath.Join(gitDir, "objects", "info", "alternates")
	if _, err := os.Lstat(alt); os.IsNotExist(err) { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return nil
	}
	if err := os.WriteFile(alt, []byte(checkoutObjects(checkout)+"\n"), 0o600); err != nil { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("reset the clone's alternates: %w", err)
	}
	return nil
}

// uncommitted says whether the clone's working tree has changes git would
// lose (modified or untracked files). It runs host git, which is safe only
// after makeCloneSafe: no config of the agent's, hooks and fsmonitor off.
//
// It never looks into a repository inside the clone: git would run there with
// the config the agent wrote (a clean filter is a command of its choice). One
// that is there counts as uncommitted.
func uncommitted(ctx context.Context, dir string) bool {
	out, err := Git(ctx, dir, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil || out != "" {
		return true // an unreadable status counts as uncommitted
	}
	subs, err := gitlinks(ctx, dir)
	if err != nil {
		return true
	}
	for _, name := range subs {
		// A submodule nobody filled is an empty folder.
		if in, rerr := os.ReadDir(filepath.Join(dir, name)); !errors.Is(rerr, fs.ErrNotExist) && (rerr != nil || len(in) > 0) {
			return true
		}
	}
	return false
}

// gitlinks are the paths the clone's index has as repositories of their own.
func gitlinks(ctx context.Context, dir string) ([]string, error) {
	index, err := Git(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range strings.Split(index, "\x00") {
		if _, name, ok := strings.Cut(e, "\t"); ok && strings.HasPrefix(e, "160000 ") {
			out = append(out, name)
		}
	}
	return out, nil
}

// disarmNested renames the .git of every repository inside the clone, as
// disarmGit does for a scratch folder: the owner's own git status would go in
// and run what its config names. The root keeps a planted symlink from
// reaching a repository outside the clone.
func disarmNested(ctx context.Context, dir string) error {
	subs, err := gitlinks(ctx, dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range subs {
		p := filepath.Join(name, ".git")
		if _, err = root.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = root.Rename(p, p+"-from-agent-"+utc.Now().Format("20060102150405"))
		}
		if err != nil {
			return fmt.Errorf("set aside the repository the agent made in %s: %w", name, err)
		}
	}
	return nil
}

// strayCommits says whether the clone has commits that reading out the branch
// leaves behind: a stash, another branch or tag, a detached HEAD. What came
// with the clone (the checkout's other branches) does not count.
func strayCommits(ctx context.Context, dir, branch string) bool {
	out, err := Git(ctx, dir, "rev-list", "--count", "HEAD", "--all", "--not", "refs/heads/"+branch, "--glob=refs/remotes/*")
	return err != nil || out != "0"
}
