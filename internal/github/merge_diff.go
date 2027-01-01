package github

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ComparedFile is a changed file as the compare API lists it.
type ComparedFile struct {
	Filename  string `json:"filename"`
	Previous  string `json:"previous_filename"` // of a rename
	Status    string `json:"status"`
	Patch     string `json:"patch"` // missing for binary and very large changes
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// treeEntry is a file of a commit. The zero value is no file.
type treeEntry struct{ mode, sha string }

func (e treeEntry) regular() bool { return e.mode == "100644" || e.mode == "100755" }

// tree is all files of a commit by path.
type tree map[string]treeEntry

// mergedValue is what a merge makes of a value that was base and is ours and
// theirs now. ok is false when both changed it, each in its own way.
func mergedValue[T comparable](base, ours, theirs T) (out T, ok bool) {
	switch {
	case ours == theirs, base == theirs:
		return ours, true
	case base == ours:
		return theirs, true
	}
	return out, false
}

// mergeTrees reports whether every file of merged is what base, ours and theirs
// make it. edited are the files whose text both sides changed: only their lines
// can tell.
func mergeTrees(base, ours, theirs, merged tree) (edited []string, ok bool) {
	paths := map[string]bool{}
	for _, t := range []tree{base, ours, theirs, merged} {
		for path := range t {
			paths[path] = true
		}
	}
	for path := range paths {
		b, o, t, m := base[path], ours[path], theirs[path], merged[path]
		if want, one := mergedValue(b, o, t); one {
			if m != want {
				return nil, false
			}
			continue
		}
		if !b.regular() || !o.regular() || !t.regular() || !m.regular() {
			return nil, false
		}
		if mode, one := mergedValue(b.mode, o.mode, t.mode); !one || m.mode != mode {
			return nil, false
		}
		if sha, one := mergedValue(b.sha, o.sha, t.sha); !one {
			edited = append(edited, path)
		} else if m.sha != sha {
			return nil, false
		}
	}
	return edited, true
}

// sameLines reports whether merged changed the edited files of its first parent
// by exactly the lines that theirs changed since the common ancestor. ours are
// the changes of the first parent since then.
func sameLines(edited []string, ours, theirs, merged []ComparedFile) bool {
	a, b, m := byPath(ours), byPath(theirs), byPath(merged)
	for _, path := range edited {
		o, t, got := a[path], b[path], m[path]
		if !sameEdits(&o, &t, &got) {
			return false
		}
	}
	return true
}

func byPath(files []ComparedFile) map[string]ComparedFile {
	out := make(map[string]ComparedFile, len(files))
	for i := range files {
		out[files[i].Filename] = files[i]
	}
	return out
}

// sameEdits reports whether merged makes the edits of theirs, each at the place
// where ours moved it to, and no other. All three are changes of one file.
func sameEdits(ours, theirs, merged *ComparedFile) bool {
	a, okA := edits(ours)
	b, okB := edits(theirs)
	if !okA || !okB {
		return false
	}
	var want []edit
	for _, e := range b {
		shift, same := 0, false
		for _, o := range a {
			switch {
			case o.equal(&e):
				same = true
			case o.at <= e.at+len(e.del) && e.at <= o.at+len(o.del):
				return false // both changed this place: somebody had to choose
			case o.at < e.at:
				shift += len(o.add) - len(o.del)
			}
		}
		if !same {
			e.at += shift
			want = append(want, e)
		}
	}
	if merged.Status == "" { // the merge left the file as it was
		return len(want) == 0
	}
	got, ok := edits(merged)
	return ok && slices.EqualFunc(want, got, func(x, y edit) bool { return x.equal(&y) })
}

// edit replaces the lines del, the first of them line at, by add. Without del
// it puts add before line at.
type edit struct {
	at       int
	del, add []string
}

func (e *edit) equal(o *edit) bool {
	return e.at == o.at && slices.Equal(e.del, o.del) && slices.Equal(e.add, o.add)
}

var hunkHead = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+\d+(?:,\d+)? @@`)

// edits reads the patch of a modified file. ok is false when there is none or
// when it is not the whole change.
func edits(f *ComparedFile) (out []edit, ok bool) {
	// Bytes that are no text arrive as U+FFFD: two different ones look the same.
	if f.Status != "modified" || f.Patch == "" || strings.ContainsRune(f.Patch, utf8.RuneError) {
		return nil, false
	}
	at, added, deleted, open := 0, 0, 0, false
	var last *string // the changed line a "no newline" note is about
	for _, line := range strings.Split(f.Patch, "\n") {
		if h := hunkHead.FindStringSubmatch(line); h != nil {
			n, err := strconv.Atoi(h[1])
			if err != nil {
				return nil, false
			}
			if at = n; h[2] == "0" {
				at++ // the hunk names the line before
			}
			open, last = false, nil
			continue
		}
		if at == 0 || line == "" {
			return nil, false
		}
		sign, text := line[0], line[1:]
		if sign == '\\' {
			if last != nil {
				*last += "\n" + text
			}
			continue
		}
		if sign == ' ' {
			at++
			open, last = false, nil
			continue
		}
		if sign != '-' && sign != '+' {
			return nil, false
		}
		if !open {
			out, open = append(out, edit{at: at}), true
		}
		e := &out[len(out)-1]
		if sign == '-' {
			e.del = append(e.del, text)
			last = &e.del[len(e.del)-1]
			at++
			deleted++
		} else {
			e.add = append(e.add, text)
			last = &e.add[len(e.add)-1]
			added++
		}
	}
	return out, added == f.Additions && deleted == f.Deletions
}
