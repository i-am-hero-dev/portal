package codelimits

import (
	"context"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// Every open, stat and link read of the checker is made here, so that a test can record all
// that was looked up. TestLookups_AllInOnePlace keeps it so.

// stopping ends when the run is to stop: nothing more is then opened or started.
var stopping = context.Background()

// StopOn makes the end of ctx stop what the checker does. It returns an error then, and
// what it started has ended when it does.
func StopOn(ctx context.Context) { stopping = ctx }

// opening is told the path of each name before it is looked up; tests change the tree there.
var opening = func(string) {}

// WatchLookups tells see each path before it is looked up, until stop. For tests.
func WatchLookups(see func(path string)) (stop func()) {
	before := opening
	opening = see
	return func() { opening = before }
}

// openName opens name in the folder that fd holds; path is what it is called.
func openName(fd int, path, name string, flags int) (int, error) {
	opening(path)
	if err := stopping.Err(); err != nil {
		return -1, err
	}
	return unix.Openat(fd, name, flags|unix.O_CLOEXEC, 0)
}

func linkAt(dir int, path, name string) (string, error) {
	opening(path)
	buf := make([]byte, 4096)
	n, err := unix.Readlinkat(dir, name, buf)
	if err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}

func statName(dir int, path, name string, st *unix.Stat_t) error {
	opening(path)
	return unix.Fstatat(dir, name, st, unix.AT_SYMLINK_NOFOLLOW)
}

func openFile(path string, flags int, perm fs.FileMode) (*os.File, error) {
	opening(path)
	if err := stopping.Err(); err != nil {
		return nil, err
	}
	return os.OpenFile(path, flags, perm) //nolint:gosec // the caller judged the path
}

func lstat(path string) (fs.FileInfo, error) {
	opening(path)
	return os.Lstat(path)
}

func readLink(path string) (string, error) {
	opening(path)
	return os.Readlink(path)
}
