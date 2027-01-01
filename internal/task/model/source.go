// Package model — source.go defines the structured origin of a task: the
// meeting, chat, mail or document it was extracted from, with the quote and
// the position in the recording ("meeting 2026-11-26 · 01:13:15 · «quote»").
// Unlike Links (a list of things to read) a task has at most one Source: it
// answers "where did this come from", and its URL plus Offset opens the
// recording at that moment.
package model

import (
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// Source kinds. An empty kind is stored as SourceKindOther.
const (
	SourceKindMeeting = "meeting"
	SourceKindChat    = "chat"
	SourceKindEmail   = "email"
	SourceKindCall    = "call"
	SourceKindDoc     = "doc"
	SourceKindOther   = "other"
)

// SourceKinds lists every valid kind in display order (form select, errors).
var SourceKinds = []string{SourceKindMeeting, SourceKindChat, SourceKindEmail, SourceKindCall, SourceKindDoc, SourceKindOther}

// Limits that keep the task document small and the source row readable.
const (
	MaxSourceTitleLen = 200
	MaxSourceQuoteLen = 1000
	MaxSourceNoteLen  = 500
	// MaxSourceOffset is 100 hours in seconds: longer than any recording,
	// short enough to catch a milliseconds value pasted by mistake.
	MaxSourceOffset = 100 * 3600
)

// Source says where a task came from. Every text field is untrusted (agents
// write them): views escape them, and URL becomes an href only after
// SafeLinkURL.
type Source struct {
	Kind  string `bson:"kind,omitempty"  json:"kind,omitempty"`
	Title string `bson:"title,omitempty" json:"title,omitempty"`
	// At is when the meeting/call/mail happened (UTC); nil when unknown.
	At *time.Time `bson:"at,omitempty" json:"at,omitempty"`
	// Offset is the position in the recording in seconds; 0 = not set.
	Offset int `bson:"offset,omitempty" json:"offset,omitempty"`
	// Quote is the sentence the task was derived from.
	Quote string `bson:"quote,omitempty" json:"quote,omitempty"`
	// URL opens the recording/transcript/message (https, http or obsidian).
	URL  string `bson:"url,omitempty"  json:"url,omitempty"`
	Note string `bson:"note,omitempty" json:"note,omitempty"`
	// ByPerson is the person who set URL; like Link.ByPerson it says whose
	// vault a vault: URL names. Set by the service.
	ByPerson string `bson:"byPerson,omitempty" json:"-"`
}

// NormalizeSource validates a proposed source and returns it cleaned
// (trimmed, kind lower-cased, empty kind = other, At in UTC). nil in, nil out.
func NormalizeSource(in *Source) (*Source, error) {
	if in == nil {
		return nil, nil //nolint:nilnil // nil source is the valid "none" value
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = SourceKindOther
	}
	if !isSourceKind(kind) {
		return nil, errx.Validation("source kind must be one of " + strings.Join(SourceKinds, ", "))
	}
	out := &Source{
		Kind: kind, Title: strings.TrimSpace(in.Title), Quote: strings.TrimSpace(in.Quote),
		Note: strings.TrimSpace(in.Note), Offset: in.Offset,
	}
	if utf8.RuneCountInString(out.Title) > MaxSourceTitleLen {
		return nil, errx.Validation("source title must be 200 characters or less")
	}
	if utf8.RuneCountInString(out.Quote) > MaxSourceQuoteLen {
		return nil, errx.Validation("source quote must be 1000 characters or less")
	}
	if utf8.RuneCountInString(out.Note) > MaxSourceNoteLen {
		return nil, errx.Validation("source note must be 500 characters or less")
	}
	if out.Offset < 0 || out.Offset > MaxSourceOffset {
		return nil, errx.Validation("source offset must be between 0 and 100 hours")
	}
	if in.At != nil {
		at := in.At.UTC()
		out.At = &at
	}
	if strings.TrimSpace(in.URL) != "" {
		raw, _, err := ParseLinkURL(in.URL)
		if err != nil {
			return nil, errx.Validation("source " + err.Error())
		}
		out.URL = raw
	}
	if out.Title == "" && out.Quote == "" && out.URL == "" {
		return nil, errx.Validation("a source needs at least a title, a quote or a url")
	}
	return out, nil
}

func isSourceKind(k string) bool {
	for _, v := range SourceKinds {
		if v == k {
			return true
		}
	}
	return false
}

// ParseSourceTime reads the date of a source: "2006-01-02" (start of that
// day), "2006-01-02T15:04" (as a datetime-local form field sends it),
// "2006-01-02 15:04" (as FormatSourceTime prints it, so a form round-trips) or
// RFC3339, all taken as UTC unless the text carries an offset. Empty = nil.
func ParseSourceTime(raw string) (*time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil //nolint:nilnil // nil date is the valid "unknown" value
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02 15:04", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			u := t.UTC()
			return &u, nil
		}
	}
	return nil, errx.Validation("source date must be YYYY-MM-DD, YYYY-MM-DDTHH:MM or RFC3339")
}

// FormatSourceTime renders At for display and tools: a bare date for a
// midnight value (the usual "which day was the meeting"), else date and time.
func FormatSourceTime(t time.Time) string {
	t = t.UTC()
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04")
}
