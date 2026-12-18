// Package layouts — tagcolor.go gives every context (tag) a stable
// highlighter colour, like colour-coding a paper planner: the same tag is
// the same colour on every page, with nothing to configure or store.
package layouts

import (
	"hash/fnv"
	"strings"
)

// tagPalette are the chip classes from terminal.css (t-c-*), picked to be
// distinguishable from each other in both themes.
var tagPalette = []string{"t-c-blue", "t-c-yellow", "t-c-green", "t-c-pink", "t-c-violet", "t-c-teal"}

// TagClass returns the chip class for a tag key. Nested tags take the
// colour of their top level, so "errands/hardware" matches "errands".
func TagClass(key string) string {
	top, _, _ := strings.Cut(key, "/")
	h := fnv.New32a()
	_, _ = h.Write([]byte(top)) // hash.Hash.Write never returns an error
	return tagPalette[h.Sum32()%uint32(len(tagPalette))]
}
