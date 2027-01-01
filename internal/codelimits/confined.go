package codelimits

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// The tree that is checked is not trusted: each read of it goes through openIn.

func readFile(root, rel string) ([]byte, error) {
	f, err := openIn(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // only read
	return io.ReadAll(f)
}

// ReadConfined and ListConfined are for a test of the tree that reads what the checker
// compares: rel is opened below root, so nothing outside is read whatever is swapped.
func ReadConfined(root, rel string) ([]byte, error) { return readFile(root, rel) }

// ListConfined lists the folder rel below root, see ReadConfined.
func ListConfined(root, rel string) ([]fs.DirEntry, error) { return fs.ReadDir(treeFS(root), rel) }

// gone: the file is not there, also when a folder of its name became a file.
func gone(err error) bool { return os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) }

func stat(root, rel string) (fs.FileInfo, error) {
	f, err := openIn(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // only read
	return f.Stat()
}

type treeFS string

// Open implements fs.FS.
func (t treeFS) Open(name string) (fs.File, error) {
	f, err := openIn(string(t), name)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// walk is filepath.WalkDir of the tree; the names have slashes and start at its root.
func walk(root string, each fs.WalkDirFunc) error { return fs.WalkDir(treeFS(root), ".", each) }

// inputs refuses a link that leaves the tree where a check reads only after some change.
func inputs(root string) error {
	names := []string{skillFile, toolList}
	for _, l := range lists {
		names = append(names, l.file)
	}
	// The test of the server reads every entry of the list, also one that nobody changed.
	entries, err := fs.ReadDir(treeFS(root), strings.TrimSuffix(toolList, "/"))
	if err != nil && !gone(err) {
		return err
	}
	for _, e := range entries {
		names = append(names, toolList+e.Name())
	}
	for _, name := range names {
		if _, err := stat(root, name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
