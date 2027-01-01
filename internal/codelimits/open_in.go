package codelimits

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// maxLinks ends a chain of links that has no end.
const maxLinks = 40

// openIn opens rel below root one name at a time, each in the pinned folder before it and never
// through a link. The text of a link is walked the same way, so nothing outside the tree is
// looked up, and nothing of .git is opened whatever is swapped meanwhile.
func openIn(root, rel string) (*os.File, error) {
	top, err := openName(unix.AT_FDCWD, root, root, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: root, Err: err}
	}
	defer func() { _ = unix.Close(top) }() //nolint:errcheck // only read
	return openAt(top, root, rel)
}

// openBelow is openIn of a folder that is open already, so its path cannot be swapped.
func openBelow(top *os.File, rel string) (*os.File, error) {
	return openAt(int(top.Fd()), top.Name(), rel)
}

func openAt(top int, root, rel string) (*os.File, error) {
	dirs, at := []int{top}, []string{root} // the open folders and their paths
	defer func() {
		for _, fd := range dirs[1:] {
			_ = unix.Close(fd) //nolint:errcheck // only read
		}
	}()
	name := filepath.Join(root, rel)
	for left, links := strings.Split(rel, "/"), 0; len(left) > 0; {
		part, in := left[0], dirs[len(dirs)-1]
		left = left[1:]
		switch {
		case part == "" || part == ".":
			continue
		case part == ".." && len(dirs) > 1:
			_ = unix.Close(in) //nolint:errcheck // only read
			dirs, at = dirs[:len(dirs)-1], at[:len(at)-1]
			continue
		case part == "..":
			return nil, fmt.Errorf("%s is a link out of the tree", rel)
		case strings.EqualFold(part, ".git"):
			return nil, fmt.Errorf("%s is a link into .git", rel)
		}
		full := filepath.Join(at[len(at)-1], part)
		fd, err := openName(in, full, part, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK)
		switch {
		case errors.Is(err, unix.ELOOP): // a link: walk what it says
			to, lerr := linkAt(in, full, part)
			if links++; lerr != nil || links > maxLinks {
				return nil, fmt.Errorf("%s is a link that cannot be followed: %w", rel, errors.Join(lerr, err))
			}
			if path.IsAbs(to) {
				return nil, fmt.Errorf("%s is a link out of the tree", rel)
			}
			left = append(strings.Split(to, "/"), left...)
		case err != nil:
			return nil, &fs.PathError{Op: "open", Path: rel, Err: err}
		case len(left) == 0:
			return os.NewFile(uintptr(fd), name), nil
		default:
			dirs, at = append(dirs, fd), append(at, full)
			if err := isDir(fd); err != nil {
				return nil, &fs.PathError{Op: "open", Path: rel, Err: err}
			}
		}
	}
	// rel ends at a folder that is open already.
	fd, err := openName(dirs[len(dirs)-1], at[len(at)-1], ".", unix.O_RDONLY)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: rel, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}

// isDir: a file in the middle of a path is none, also before "..".
func isDir(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.ENOTDIR
	}
	return nil
}
