// Package model — source_history.go builds the activity entry of a source
// change ("set source" / "cleared source").
package model

import "time"

// DiffSource returns the activity entry for a source change: none when the
// source is the same, "set source" when it appears or changes, "cleared
// source" when it goes away. Entries reuse LinkChange (Source=true) so they
// travel in the same atomic write as the link log.
func DiffSource(old, next *Source, by string, at time.Time) []LinkChange {
	switch {
	case old == nil && next == nil:
		return nil
	case next == nil:
		return []LinkChange{{Label: SourceLabel(old), Source: true, Removed: true, By: by, At: at}}
	case old != nil && sourceEqual(old, next):
		return nil
	}
	return []LinkChange{{Label: SourceLabel(next), Source: true, By: by, At: at}}
}

// SourceLabel names a source in the log: its title, else its kind.
func SourceLabel(s *Source) string {
	if s.Title != "" {
		return s.Title
	}
	return s.Kind
}

func sourceEqual(a, b *Source) bool {
	if a.Kind != b.Kind || a.Title != b.Title || a.Offset != b.Offset || a.Quote != b.Quote || a.URL != b.URL || a.Note != b.Note {
		return false
	}
	if (a.At == nil) != (b.At == nil) {
		return false
	}
	return a.At == nil || a.At.Equal(*b.At)
}
