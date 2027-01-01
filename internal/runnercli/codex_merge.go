package runnercli

import (
	"fmt"
	"slices"
	"strings"
)

// What a finding did to the list.
type merged int

const (
	mergedNothing merged = iota // the list had it all
	mergedNew
	mergedMore // one of the list has a new cell or a higher severity now
	mergedLost // it names an entry that the list does not have, and says nothing else
)

func (p *pass) count(m merged) {
	switch m {
	case mergedNew:
		p.New++
	case mergedMore:
		p.Changed++
	case mergedLost:
		p.Lost = true
	}
}

// add takes one finding of a pass. One that names an entry by its id or root cause adds to it:
// a later pass can show that it is worse. shown is how many entries the reviewer saw before
// the pass: an id that it gives to one of its own new findings names none.
func (l *reviewPasses) add(f *finding, shown int) merged {
	at := slices.IndexFunc(l.Findings[:shown], func(old finding) bool { return f.ID != "" && strings.EqualFold(old.ID, f.ID) })
	if at < 0 && f.RootCause != "" {
		at = slices.IndexFunc(l.Findings, func(old finding) bool { return same(old.RootCause, f.RootCause) })
	}
	switch {
	case at >= 0:
		if l.Findings[at].learn(f) {
			return mergedMore
		}
		return mergedNothing
	case f.RootCause == "":
		return mergedLost
	}
	one := *f
	one.ID = fmt.Sprintf("F%d", len(l.Findings)+1)
	l.Findings = append(l.Findings, one)
	return mergedNew
}

// learn adds what more says about the same finding and reports whether that is
// anything new. The severity only rises, and no cell goes away.
func (f *finding) learn(more *finding) bool {
	has := func(cell string) bool {
		return slices.ContainsFunc(f.Cells, func(old string) bool { return same(old, cell) })
	}
	// Another new finding under this id, or only said in other words: it is kept, and
	// is worth one more look only with a cell or a severity of its own.
	if more.RootCause != "" && !same(more.RootCause, f.RootCause) && !has(more.RootCause) {
		f.Cells = append(f.Cells, more.RootCause)
	}
	learned := false
	for _, c := range more.Cells {
		if !has(c) {
			f.Cells, learned = append(f.Cells, c), true
		}
	}
	if rank(more.Severity) > rank(f.Severity) {
		f.Severity, learned = more.Severity, true
	}
	if !learned {
		return false
	}
	if more.Where != "" && !strings.Contains(f.Where, more.Where) {
		f.Where = strings.TrimPrefix(f.Where+"; "+more.Where, "; ")
	}
	if more.Fix != "" && !same(more.Fix, f.Fix) { // it knows of all cells
		f.Fix = more.Fix
	}
	return true
}

// rank orders the severities; a word that is none of them ranks lowest.
func rank(severity string) int { return slices.Index([]string{"nit", "should", "blocker"}, severity) }
