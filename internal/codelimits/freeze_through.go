package codelimits

import (
	"io/fs"
	"path"
)

// fixed are the files that are read by their path.
func fixed() []string {
	out := []string{skillFile}
	for _, l := range lists {
		out = append(out, l.file)
	}
	return out
}

// through walks the path only when a link on it is tracked or was kept by the rules: else
// what they leave out stays out.
func (s *snapshot) through(name string, listed bool) error {
	for p := name; p != "."; p = path.Dir(p) {
		if s.made[p]&fs.ModeSymlink == 0 || !s.queued[p] {
			continue
		}
		if !listed {
			_, err := s.walkLink(name)
			return err
		}
		to, err := s.walkLink(name + "/.") // a path goes on below each link of it
		if err != nil {
			return err
		}
		return s.entries(to)
	}
	return nil
}

// entries keeps what is directly in an ignored folder that is listed, and nothing below.
func (s *snapshot) entries(folder string) error {
	if !s.under(folder) || !s.made[folder].IsDir() {
		return nil
	}
	names, err := s.list(folder)
	if err != nil {
		return err
	}
	for _, rel := range names {
		if err := s.need(rel); err != nil {
			return err
		}
		s.listed[rel] = true // the list reads the entry, not a folder it leads to
	}
	return nil
}

// take keeps an ignored folder whole, as a package may be; of a kept one what git ignores
// stays out, and of one with tracked files only those were asked for.
func (s *snapshot) take(to string) error {
	if s.under(to) && s.made[to].IsDir() && !s.tracked[to] {
		return s.whole(to)
	}
	return nil
}
