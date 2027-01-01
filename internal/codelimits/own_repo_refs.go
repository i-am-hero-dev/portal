package codelimits

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// openUnlinked opens rel below top and refuses a link at any part of it: a ref that is a
// link is not followed, also when it stays inside.
func openUnlinked(top *os.File, rel string) (*os.File, error) {
	at, parts := top, strings.Split(rel, "/")
	for i, part := range parts {
		full := filepath.Join(at.Name(), part)
		fd, err := openName(int(at.Fd()), full, part, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK)
		if at != top {
			_ = at.Close() //nolint:errcheck // only read
		}
		switch {
		case errors.Is(err, unix.ELOOP):
			return nil, refusedLink(strings.Join(parts[:i+1], "/"))
		case err != nil:
			return nil, &fs.PathError{Op: "open", Path: rel, Err: err}
		}
		at = os.NewFile(uintptr(fd), full)
	}
	return at, nil
}

// noLinks is a copier's take that refuses every link.
func noLinks(rel string, link bool) (bool, error) {
	if link {
		return false, refusedLink(rel)
	}
	return true, nil
}

// ofClone asks git about the config of the clone. Git reads a copy of it as a plain file: it
// follows no include and runs nothing for that.
func ofClone(gitDir *os.File, dir string, args ...string) (out string, err error) {
	left := int64(maxState)
	config := &copier{own: dir, left: &left}
	if err := config.state(gitDir, "config"); err != nil {
		return "", err
	}
	copied := filepath.Join(dir, "config")
	defer func() {
		if gone := os.Remove(copied); !errors.Is(gone, fs.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}()
	return git(dir, append([]string{"config", "--file", copied}, args...)...)
}

// objectFormat is the hash of the clone's objects, which the copy must share.
func objectFormat(gitDir *os.File, dir string) (string, error) {
	out, err := ofClone(gitDir, dir, "--default", "sha1", "--get", "extensions.objectformat")
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("the config of the clone cannot be read: %w", err)
	}
	if err != nil {
		return "", err
	}
	switch format := strings.TrimSpace(out); format {
	case "sha1", "sha256":
		return format, nil
	default:
		return "", fmt.Errorf("the clone has objects of the unknown format %q", format)
	}
}
