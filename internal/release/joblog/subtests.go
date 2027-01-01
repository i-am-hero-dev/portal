package joblog

import (
	"slices"
	"strings"
)

// subtests finds out whether a failing test has a failing subtest. It keeps the sorted
// names of each package and no parts of them: a name may have thousands of levels.
type subtests map[string][]string

func newSubtests(all []*goTest) subtests {
	s := subtests{}
	for _, t := range all {
		s[t.pkg] = append(s[t.pkg], t.name)
	}
	for _, names := range s {
		slices.Sort(names)
	}
	return s
}

func (s subtests) of(t *goTest) bool {
	names, prefix := s[t.pkg], t.name+"/"
	at, _ := slices.BinarySearch(names, prefix)
	return at < len(names) && strings.HasPrefix(names[at], prefix)
}
