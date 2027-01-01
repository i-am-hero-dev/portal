package codelimits

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// identity tells two entries of a disk apart.
type identity struct{ dev, ino uint64 }

// add puts the name into the copy as what it is in the tree: an empty folder or file, or
// the same link. A name that is not there, and a pipe or a device, is left out. Everything
// is created anew, so no folder on the way of a write is one that a link stands for.
func (s *snapshot) add(rel string) error {
	if _, ok := s.made[rel]; ok {
		return nil
	}
	parent, err := s.parent(rel)
	if gone(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }() //nolint:errcheck // only read
	full := filepath.Join(parent.Name(), path.Base(rel))
	var st unix.Stat_t
	if err := statName(int(parent.Fd()), full, path.Base(rel), &st); errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return &fs.PathError{Op: "stat", Path: rel, Err: err}
	}
	var mode fs.FileMode
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		mode = fs.ModeDir
	case unix.S_IFLNK:
		mode = fs.ModeSymlink
	case unix.S_IFREG:
	default:
		return nil
	}
	to := filepath.Join(s.dir, filepath.FromSlash(rel))
	from := identity{uint64(st.Dev), uint64(st.Ino)}
	there, err := copied(to)
	switch {
	case err == nil && s.origin[there] == from: // another spelling of a name that is in the copy
		s.made[rel] = mode
		return nil
	case err == nil:
		return &fs.PathError{Op: "copy", Path: rel, Err: errors.New("two names of the tree are one in the copy")}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	switch mode {
	case fs.ModeDir:
		err = os.Mkdir(to, 0o700)
	case fs.ModeSymlink:
		var text string
		if text, err = linkAt(int(parent.Fd()), full, path.Base(rel)); err == nil {
			err = os.Symlink(text, to)
		}
	default:
		err = placeholder(to)
	}
	if err != nil {
		return err
	}
	if there, err = copied(to); err != nil {
		return err
	}
	s.made[rel], s.origin[there] = mode, from
	return nil
}

// copied is the identity of the entry of the copy.
func copied(name string) (identity, error) {
	info, err := lstat(name)
	if err != nil {
		return identity{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return identity{}, errors.New("this system does not tell the files of a disk apart")
	}
	return identity{uint64(st.Dev), uint64(st.Ino)}, nil
}

// parent is the folder of rel in the tree, open.
func (s *snapshot) parent(rel string) (*os.File, error) {
	if path.Dir(rel) == "." {
		return openBelow(s.top, ".")
	}
	return openUnlinked(s.top, path.Dir(rel))
}

// borrow puts the ignore file of a sparse checkout, which only the index has, into its
// folder while the names are judged: git reads it from there in the clone.
func (s *snapshot) borrow(folder string) error {
	rel, ok := s.sparse[folder]
	if !ok {
		return nil
	}
	if _, there := s.made[rel]; there {
		return nil
	}
	text, err := git(s.dir, "cat-file", "blob", ":"+rel)
	if err != nil {
		return err
	}
	to := filepath.Join(s.dir, filepath.FromSlash(rel))
	out, err := openFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	s.borrowed = append(s.borrowed, to)
	_, err = out.WriteString(text)
	return errors.Join(err, out.Close())
}

// giveBack removes the borrowed files: git reads them from the index again.
func (s *snapshot) giveBack() error {
	var errs error
	for _, name := range s.borrowed {
		errs = errors.Join(errs, os.Remove(name))
	}
	return errs
}
