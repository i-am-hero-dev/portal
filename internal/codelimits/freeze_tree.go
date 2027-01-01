package codelimits

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// snapshot fills the copy from the tree, one level of folders at a time: the ignore rules
// of a level are copied once and decide what of it is opened. Nothing of the tree is opened
// through a link.
type snapshot struct {
	top     *os.File // the tree
	dir     string   // the copy
	made    map[string]fs.FileMode
	ignored map[string]bool
	tracked map[string]bool // the files of the index, and the folders above them
	modules map[string]bool // submodules: git does not look into them
	taken   map[string]bool // folders kept whole
	files   []string        // to get their text
	links   []string        // kept, so what they lead to is needed
	queued  map[string]bool // the names in files and links
	passed  map[string]bool // links that a path goes on below
	listed  map[string]bool // entries of an ignored folder that is listed
	// origin says for each entry of the copy which one of the tree it was made from.
	origin   map[identity]identity
	sparse   map[string]string // by folder, the ignore file that a sparse checkout left out
	borrowed []string
}

func copyTree(root, dir string) error {
	fd, err := openName(unix.AT_FDCWD, root, root, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return &fs.PathError{Op: "open", Path: root, Err: err}
	}
	s := &snapshot{top: os.NewFile(uintptr(fd), root), dir: dir, made: map[string]fs.FileMode{},
		ignored: map[string]bool{}, tracked: map[string]bool{}, modules: map[string]bool{},
		taken: map[string]bool{}, queued: map[string]bool{}, passed: map[string]bool{}, listed: map[string]bool{}, origin: map[identity]identity{}, sparse: map[string]string{}}
	defer func() { _ = s.top.Close() }() //nolint:errcheck // only read
	index, err := s.index()
	if err != nil {
		return err
	}
	for level := []string{"."}; len(level) > 0; {
		if level, err = s.level(level); err != nil {
			return err
		}
	}
	// What is tracked stays, also under an ignored folder.
	if err := s.tracks(index); err != nil {
		return err
	}
	if err := s.follow(); err != nil {
		return err
	}
	if err := s.fill(); err != nil {
		return err
	}
	return s.giveBack()
}

// index lists the files of the index, and notes them and the folders above them.
func (s *snapshot) index() ([]string, error) {
	out, err := git(s.dir, "ls-files", "-t", "-s", "-z")
	if err != nil {
		return nil, err
	}
	var names []string
	for entry := range strings.SplitSeq(out, "\x00") {
		info, rel, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		if strings.Contains(info, " 160000 ") {
			s.modules[rel] = true
		}
		if strings.HasPrefix(info, "S ") && path.Base(rel) == ".gitignore" {
			s.sparse[path.Dir(rel)] = rel
		}
		names = append(names, rel)
		for p := rel; p != "."; p = path.Dir(p) {
			s.tracked[p] = true
		}
	}
	return names, nil
}

// level lists the folders, puts their names into the copy, asks git which are ignored and
// returns the folders to list next.
func (s *snapshot) level(folders []string) ([]string, error) {
	var names []string
	unread := map[string]error{} // a .gitignore that cannot be read counts only when kept
	for _, folder := range folders {
		in, err := s.list(folder)
		if err != nil {
			return nil, err
		}
		for _, rel := range in {
			if err := s.add(rel); err != nil {
				return nil, err
			}
			if mode, ok := s.made[rel]; ok && mode.IsRegular() && path.Base(rel) == ".gitignore" {
				if err := s.text(rel); errors.Is(err, fs.ErrPermission) {
					unread[rel] = err
				} else if err != nil {
					return nil, err
				}
			}
		}
		if err := s.borrow(folder); err != nil {
			return nil, err
		}
		names = append(names, in...)
	}
	if err := s.judge(names); err != nil {
		return nil, err
	}
	var next []string
	for _, rel := range names {
		mode, ok := s.made[rel]
		if !ok { // a pipe, a socket, or gone since the listing
			continue
		}
		isDir := mode.IsDir()
		switch {
		case s.modules[rel] && isDir: // nothing of it is judged
			if err := s.whole(rel); err != nil {
				return nil, err
			}
		case s.ignored[rel] && path.Base(rel) == ".gitignore" && mode.IsRegular():
			// it still rules its folder, so the copy keeps it
		case s.ignored[rel]:
			if err := s.drop(rel); err != nil {
				return nil, err
			}
		case unread[rel] != nil:
			return nil, unread[rel]
		case isDir:
			next = append(next, rel)
		case mode&fs.ModeSymlink != 0:
			s.link(rel)
		case mode.IsRegular() && path.Base(rel) != ".gitignore":
			s.file(rel)
		}
	}
	return next, nil
}

// list names what is in the folder, but for a .git.
func (s *snapshot) list(folder string) ([]string, error) {
	var dir *os.File
	var err error
	if folder == "." {
		dir, err = openBelow(s.top, ".")
	} else {
		dir, err = openUnlinked(s.top, folder)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }() //nolint:errcheck // only read
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	var out []string
	for _, name := range names {
		if !strings.EqualFold(name, ".git") {
			out = append(out, path.Join(folder, name))
		}
	}
	return out, nil
}

// judge asks git which of the names the rules of the copy ignore.
func (s *snapshot) judge(names []string) error {
	var asked strings.Builder
	for _, rel := range names {
		asked.WriteString("./" + rel + "\x00") // "./": a name that starts with ":" is no magic
	}
	if asked.Len() == 0 {
		return nil
	}
	out, err := gitFed(s.dir, asked.String(), "check-ignore", "--no-index", "-z", "--stdin")
	if err != nil && !exitedWith(err, 1) { // 1: none is ignored
		return err
	}
	for name := range strings.SplitSeq(out, "\x00") {
		if name != "" {
			s.ignored[strings.TrimPrefix(name, "./")] = true
		}
	}
	return nil
}

// drop takes an ignored name out of the copy again.
func (s *snapshot) drop(rel string) error {
	delete(s.made, rel)
	return os.RemoveAll(filepath.Join(s.dir, filepath.FromSlash(rel)))
}
