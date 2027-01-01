package codelimits

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// need keeps a name of a folder that is taken whole, and notes it when it is a link.
func (s *snapshot) need(rel string) error {
	_, had := s.made[rel]
	if err := s.add(rel); err != nil {
		return err
	}
	switch mode, ok := s.made[rel]; {
	case !ok:
	case mode&fs.ModeSymlink != 0:
		s.link(rel)
	case mode.IsRegular() && !had:
		s.file(rel)
	}
	return nil
}

func (s *snapshot) file(name string) {
	if !s.queued[name] {
		s.queued[name] = true
		s.files = append(s.files, name)
	}
}

func (s *snapshot) link(name string) {
	if !s.queued[name] {
		s.queued[name] = true
		s.links = append(s.links, name)
	}
}

// tracks keeps each file of the index along its own path, also where a link now stands for one
// of its folders. A link that is in the index is followed too.
func (s *snapshot) tracks(index []string) error {
	for _, rel := range index {
		if _, err := s.walkLink(rel); err != nil {
			return err
		}
		if s.made[rel]&fs.ModeSymlink != 0 {
			s.link(rel)
		}
	}
	return nil
}

// follow keeps what is read through links: the tool list, which is listed, the files that are
// read by their path, and what a link leads to that nothing else passes through.
func (s *snapshot) follow() error {
	listed := strings.TrimSuffix(toolList, "/")
	if err := s.through(listed, true); err != nil {
		return err
	}
	for _, name := range fixed() {
		if err := s.through(name, false); err != nil {
			return err
		}
	}
	for done := 0; done < len(s.links); { // whole adds to them
		links := s.links[done:]
		done = len(s.links)
		ends := make([]string, len(links))
		for i, link := range links { // all are walked before one is taken
			to, err := s.walkLink(link)
			if err != nil {
				return err
			}
			ends[i] = to
		}
		for i, link := range links {
			if s.passed[link] || s.listed[link] { // what is read through it has its own path
				continue
			}
			if err := s.take(ends[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// under: rel or a folder above it is ignored.
func (s *snapshot) under(rel string) bool {
	for p := rel; p != "." && p != "/" && p != ""; p = path.Dir(p) {
		if s.ignored[p] {
			return true
		}
	}
	return false
}

// walkLink walks a path as openIn does, keeping each name on the way, and says where it
// ends: "" when that is nowhere in the tree.
func (s *snapshot) walkLink(link string) (string, error) {
	var at []string // folders and no links
	for left, links := strings.Split(link, "/"), 0; len(left) > 0; {
		part := left[0]
		left = left[1:]
		switch {
		case part == "" || part == ".":
			continue
		case part == ".." && len(at) > 0:
			at = at[:len(at)-1]
			continue
		case part == ".." || strings.EqualFold(part, ".git"):
			return "", nil
		}
		name := path.Join(path.Join(at...), part)
		_, had := s.made[name]
		if err := s.add(name); err != nil {
			return "", err
		}
		mode, ok := s.made[name]
		switch {
		case !ok:
			return "", nil
		case mode.IsDir():
			at = append(at, part)
			continue
		case mode.IsRegular() && len(left) > 0: // nothing is below a file
			return "", nil
		case mode.IsRegular():
			if !had || part != ".gitignore" { // the rules were read once
				s.file(name)
			}
			at = append(at, part)
			continue
		}
		text, err := readLink(filepath.Join(s.dir, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		if links++; links > maxLinks || path.IsAbs(text) {
			return "", nil
		}
		s.passed[name] = s.passed[name] || len(left) > 0
		left = append(strings.Split(text, "/"), left...)
	}
	return path.Join(at...), nil
}

// whole keeps all that is in the folder.
func (s *snapshot) whole(folder string) error {
	if s.taken[folder] { // many links may name one folder
		return nil
	}
	s.taken[folder] = true
	names, err := s.list(folder)
	if err != nil {
		return err
	}
	for _, rel := range names {
		if err := s.need(rel); err != nil {
			return err
		}
		if s.made[rel].IsDir() {
			if err := s.whole(rel); err != nil {
				return err
			}
		}
	}
	return nil
}

// fill gives the kept files their text.
func (s *snapshot) fill() error {
	for _, rel := range s.files {
		if err := s.text(rel); err != nil {
			return err
		}
	}
	return nil
}

// text copies the file over its placeholder and keeps whether it can be run: git tells the
// two apart.
func (s *snapshot) text(rel string) (err error) {
	from, err := openUnlinked(s.top, rel)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }() //nolint:errcheck // only read
	var st unix.Stat_t
	if err = unix.Fstat(int(from.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return &fs.PathError{Op: "read", Path: rel, Err: errors.New("it stopped being a file while the tree was copied")}
	}
	to := filepath.Join(s.dir, filepath.FromSlash(rel))
	out, err := openFile(to, os.O_WRONLY|os.O_TRUNC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if err = out.Chmod(0o600 | fs.FileMode(st.Mode)&0o100); err != nil {
		return err
	}
	_, err = io.Copy(out, from)
	return err
}

func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}
