package codelimits

import (
	"fmt"
	"os"
)

// Freeze copies the tree at root into a repository of its own, which nobody else writes. No
// git command reads the clone, so nothing its settings name is run or followed. drop removes
// the copy.
func Freeze(root string) (dir string, drop func(), err error) {
	dir, err = os.MkdirTemp("", "rules-tree-")
	if err != nil {
		return "", nil, err
	}
	made := dir                              // a failure returns no dir
	drop = func() { _ = os.RemoveAll(made) } //nolint:errcheck // a temporary copy
	if err = FreezeInto(root, made); err != nil {
		drop()
		return "", nil, err
	}
	return dir, drop, nil
}

// FreezeInto is Freeze into the empty folder dir. What git ignores is not opened, but for
// what is tracked and what a kept link leads to.
func FreezeInto(root, dir string) error {
	if err := ownRepository(root, dir); err != nil {
		return fmt.Errorf("make a repository for the copy: %w", err)
	}
	if err := ownExcludes(root, dir); err != nil {
		return fmt.Errorf("take the excluded names of the clone: %w", err)
	}
	if err := copyTree(root, dir); err != nil {
		return fmt.Errorf("copy the tree: %w", err)
	}
	return unflag(dir)
}

// placeholder creates an empty file and never writes through what is there: on a disk that
// folds names, two names of the tree are one in the copy.
func placeholder(to string) error {
	f, err := openFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}
