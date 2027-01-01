package codelimits

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// gitDirOf is the git folder of the tree at root, open. A .git file is not taken: it names a
// folder elsewhere, which could only be checked after it was opened.
func gitDirOf(root string) (*os.File, error) {
	dot := filepath.Join(root, ".git")
	info, err := lstat(dot)
	switch {
	case err != nil:
		return nil, err
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, errors.New(".git is a link, which the checker does not follow")
	case !info.IsDir():
		return nil, errors.New(".git is a file, as in a linked worktree: the built checker takes only a clone")
	}
	gitDir, err := openDir(dot)
	if err != nil {
		return nil, err
	}
	if found, err := has(gitDir, "commondir"); found || err != nil {
		no := errors.New(".git is a folder that names another one in commondir")
		return nil, errors.Join(no, err, gitDir.Close())
	}
	return gitDir, nil
}

// openDir opens a folder whose path is its own, never a link in its place.
func openDir(name string) (*os.File, error) {
	return openFile(name, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
}
