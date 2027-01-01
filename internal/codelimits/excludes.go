package codelimits

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"strings"
)

// ownExcludes adds the names that core.excludesFile of the clone excludes to those of the
// copy, when that is a plain file in the tree. Any other value hides nothing.
func ownExcludes(root, dir string) error {
	rel, err := excludesFile(root, dir)
	if err != nil || rel == "" {
		return err
	}
	file, err := openIn(root, rel)
	if err != nil {
		return nil //nolint:nilerr // not there, not readable, or it leads out of the tree
	}
	excluded, err := readState(file)
	if err != nil {
		return nil //nolint:nilerr // no plain file of a usual size
	}
	to := filepath.Join(dir, ".git", "info", "exclude")
	own, err := readPlain(to)
	if err != nil {
		return err
	}
	// First, so that a line of info/exclude wins, as it does in the clone.
	all := append(append(excluded, '\n'), own...)
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	out, err := openFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(all)
	return errors.Join(err, out.Close())
}

// readPlain reads a file of the copy, nothing when there is none.
func readPlain(name string) ([]byte, error) {
	f, err := openFile(name, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readState(f)
}

// excludesFile is the path below root that the config of the clone names, "" when it names
// none there.
func excludesFile(root, dir string) (string, error) {
	gitDir, err := gitDirOf(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = gitDir.Close() }() //nolint:errcheck // only read
	out, err := ofClone(gitDir, dir, "--path", "--get", "core.excludesFile")
	var exit *exec.ExitError
	if errors.As(err, &exit) { // not set, or a value that git cannot expand
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(out, "\n")
	if filepath.IsAbs(name) {
		top, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		if name, err = filepath.Rel(top, name); err != nil {
			return "", nil //nolint:nilerr // it has no path below root
		}
	}
	if !filepath.IsLocal(name) {
		return "", nil
	}
	return filepath.ToSlash(filepath.Clean(name)), nil
}
