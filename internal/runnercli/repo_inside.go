package runnercli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var errRepoInside = errors.New("it has a git repository inside")

// noRepoInside fails when a git repository is somewhere below the worktree at path, or when
// it cannot be read. Its commits may be nowhere else, and git does not tell of one in a
// folder that it ignores: `git worktree remove` deletes that without a word.
func noRepoInside(path string) error {
	return filepath.WalkDir(path, func(at string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fmt.Errorf("look for repositories inside: %w", err)
		case d.Name() == ".git" && filepath.Dir(at) == filepath.Clean(path):
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil // a worktree has a file there
		case d.Name() == ".git" || d.IsDir() && isBareRepo(at):
			return fmt.Errorf("%w: %s", errRepoInside, at)
		}
		return nil
	})
}

// isBareRepo: the folder has what git itself looks for.
func isBareRepo(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}
