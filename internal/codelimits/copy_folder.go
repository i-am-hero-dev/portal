package codelimits

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// maxCopy bounds what is copied of a git folder; the objects of this repo are far below it.
const maxCopy = 4 << 30

var (
	errVanished = errors.New("a pack of the clone went away while it was copied")
	errTooMuch  = fmt.Errorf("the git folder of the clone holds more than %d bytes", int64(maxCopy))
)

// copier copies the plain files of a git folder into own. Each folder is listed and read
// through its open descriptor, so a swap does not lead anywhere else. Links are left out.
type copier struct {
	own  string
	left *int64
	// take says whether a name is copied or, for a folder, entered.
	take func(rel string, link bool) (bool, error)
	// vanished is the error for a file that went away meanwhile; nil leaves it out.
	vanished error
}

func (c *copier) folder(top *os.File, rel string) error {
	dir, err := openBelow(top, rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.open(dir, rel)
}

// open copies the entries of the open folder and closes it.
func (c *copier) open(dir *os.File, rel string) error {
	defer func() { _ = dir.Close() }() //nolint:errcheck // only read
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(c.own, filepath.FromSlash(rel)), 0o700); err != nil {
		return err
	}
	for _, name := range names {
		if err := c.entry(dir, name, path.Join(rel, name)); err != nil {
			return err
		}
	}
	return nil
}

func (c *copier) entry(dir *os.File, name, rel string) (err error) {
	full := filepath.Join(dir.Name(), name)
	fd, err := openName(int(dir.Fd()), full, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK)
	switch {
	case errors.Is(err, unix.ELOOP):
		_, err = c.take(rel, true)
		return err
	case errors.Is(err, unix.ENOENT):
		return c.vanished
	case err != nil:
		return &fs.PathError{Op: "open", Path: rel, Err: err}
	}
	file := os.NewFile(uintptr(fd), full)
	taken, err := c.take(rel, false)
	if err != nil || !taken {
		return errors.Join(err, file.Close())
	}
	info, err := file.Stat()
	if err == nil && info.IsDir() {
		return c.open(file, rel)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	return c.file(file, rel)
}

func (c *copier) file(from *os.File, rel string) (err error) {
	out, err := openFile(filepath.Join(c.own, filepath.FromSlash(rel)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	n, err := io.Copy(out, io.LimitReader(from, *c.left+1))
	if *c.left -= n; err == nil && *c.left < 0 {
		return errTooMuch
	}
	return err
}
