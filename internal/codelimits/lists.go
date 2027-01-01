package codelimits

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

// shrinking is a list of files that broke a rule when tests came under it, each with how
// often. It only shrinks: no new file, no higher number, and a file that got better takes
// its number down in the same change.
type shrinking struct {
	file string
	// check is the source file that brought the rule: a base without it had no list yet.
	check string
	// fix says what to do instead of a longer list.
	fix string
	// find names what breaks the rule now; nil when Lines does it.
	find func([]*source) offenders
}

var lists = []shrinking{
	{longFile, "internal/codelimits/lines.go", "split the file", nil},
	{serverFile, serverCheck, "mock the storage with mockery", onServers},
	{fakeFile, fakeCheck, "use a mock made by mockery", fakes},
}

// read returns the number of each file. A list that is not there is empty.
func (l shrinking) read(root string) (map[string]int, error) {
	raw, err := readFile(root, l.file)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return l.parse(string(raw))
}

// parse reads a path and a number on each line, # starts a comment.
func (l shrinking) parse(text string) (map[string]int, error) {
	out := map[string]int{}
	for row := range strings.Lines(text) {
		f := strings.Fields(row)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if len(f) != 2 {
			return nil, fmt.Errorf("%s: want a path and a number: %q", l.file, strings.TrimSpace(row))
		}
		n, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.file, err)
		}
		out[f[0]] = n
	}
	return out, nil
}

// against compares what was found in the tree with the list: both have to be the same.
func (l shrinking) against(root string, found map[string]int, what string) ([]string, error) {
	listed, err := l.read(root)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range slices.Sorted(maps.Keys(found)) {
		switch n, was := found[p], listed[p]; {
		case n > was:
			out = append(out, fmt.Sprintf("%s has %d %s, %d allowed: %s", p, n, what, was, l.fix))
		case n < was:
			out = append(out, fmt.Sprintf("%s has %d %s now: write %d for it in %s", p, n, what, n, l.file))
		}
	}
	for _, p := range slices.Sorted(maps.Keys(listed)) {
		if _, still := found[p]; still {
			continue
		}
		// The public repository has the lists, but not every file: one that a change
		// took away is found by its diff, see shrank.
		if _, err := stat(root, p); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("%s has no %s now: remove it from %s", p, what, l.file))
	}
	return out, nil
}

// shrunk: a list gets no new entry and no higher number, but for code that moved, and an empty
// one stays, or a new one could begin. It is compared with where the branch left.
func (d *diff) shrunk() ([]string, error) {
	var out []string
	for _, l := range lists {
		more, err := d.shrank(l)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func (d *diff) shrank(l shrinking) ([]string, error) {
	var out []string
	if l.file != longFile { // Lines says it of that one
		listed, err := l.read(d.root)
		if err != nil {
			return nil, err
		}
		for _, p := range slices.Sorted(maps.Keys(listed)) {
			if d.file(p) == nil {
				continue
			}
			if _, err := stat(d.root, p); os.IsNotExist(err) {
				out = append(out, fmt.Sprintf("%s is gone: remove it from %s", p, l.file))
			} else if err != nil {
				return nil, err
			}
		}
	}
	if d.file(l.file) == nil {
		return out, nil
	}
	old, there, err := d.before(l.file)
	if err != nil {
		return nil, err
	}
	if !there {
		_, checked, err := d.before(l.check)
		if err != nil || !checked { // the change that brings the check and its list
			return out, err
		}
	}
	if _, err = stat(d.root, l.file); os.IsNotExist(err) {
		return []string{l.file + " is gone: keep it, also when it names no file"}, nil
	}
	was, err := l.parse(old)
	if err != nil {
		return nil, err
	}
	now, err := l.read(d.root)
	if err != nil {
		return nil, err
	}
	moved := func(string) bool { return false }
	if l.file != longFile {
		if moved, err = d.moved(l, was, now); err != nil {
			return nil, err
		}
	}
	for _, p := range slices.Sorted(maps.Keys(now)) {
		if now[p] > was[p] && !moved(p) {
			out = append(out, fmt.Sprintf("%s: %s %d: this list only shrinks, %s", l.file, p, now[p], l.fix))
		}
	}
	return out, nil
}
